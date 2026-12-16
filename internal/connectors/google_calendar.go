package connectors

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func (m *GoogleGmailManager) httpClient() *http.Client {
	if m.HTTP != nil {
		return m.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func (m *GoogleGmailManager) calBase() string {
	if m.CalBase != "" {
		return strings.TrimRight(m.CalBase, "/")
	}
	return googleDefaultCal
}

func (m *GoogleGmailManager) doGoogleGetWithRetry(ctx context.Context, accessToken, rawURL string, maxBytes int64) ([]byte, int, error) {
	backoffs := []time.Duration{300 * time.Millisecond, 900 * time.Millisecond}
	var lastStatus int
	var lastErr error
	for attempt := 0; attempt <= len(backoffs); attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(backoffs[attempt-1])
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, lastStatus, ctx.Err()
			case <-timer.C:
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, 0, err
		}
		req.Header.Set("Authorization", "Bearer "+accessToken)
		resp, err := m.httpClient().Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
		_ = resp.Body.Close()
		lastStatus = resp.StatusCode
		if rerr != nil {
			lastErr = rerr
			continue
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return body, resp.StatusCode, nil
		}
		lastErr = fmt.Errorf("google_api_status_%d", resp.StatusCode)
		if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode < 500 {
			return body, resp.StatusCode, lastErr
		}
	}
	return nil, lastStatus, lastErr
}

// -----------------------------------------------------------------------------
// Google Calendar REST API v3 Event Fetcher (Multi-Calendar + Paginated)
// -----------------------------------------------------------------------------

// GoogleCalendarInfo describes one calendar from the user's Google Calendar list.
type GoogleCalendarInfo struct {
	ID              string `json:"id"`
	Summary         string `json:"summary"`
	Description     string `json:"description,omitempty"`
	Primary         bool   `json:"primary"`
	BackgroundColor string `json:"backgroundColor,omitempty"`
	AccessRole      string `json:"accessRole,omitempty"`
	TimeZone        string `json:"timeZone,omitempty"`
	Selected        bool   `json:"selected"`
}

// ListGoogleCalendars lists all calendars visible to the authorized Google account.
func (m *GoogleGmailManager) ListGoogleCalendars(ctx context.Context, accessToken string) ([]GoogleCalendarInfo, error) {
	var all []GoogleCalendarInfo
	pageToken := ""
	for page := 0; page < 5; page++ {
		calListURL := fmt.Sprintf("%s/calendar/v3/users/me/calendarList?maxResults=100", m.calBase())
		if pageToken != "" {
			calListURL += "&pageToken=" + url.QueryEscape(pageToken)
		}
		body, status, err := m.doGoogleGetWithRetry(ctx, accessToken, calListURL, 4<<20)
		if err != nil {
			if status > 0 {
				return nil, fmt.Errorf("google_calendar_list_failed: status=%d", status)
			}
			return nil, err
		}
		var payload struct {
			NextPageToken string `json:"nextPageToken"`
			Items         []struct {
				ID              string `json:"id"`
				Summary         string `json:"summary"`
				Description     string `json:"description"`
				Primary         bool   `json:"primary"`
				BackgroundColor string `json:"backgroundColor"`
				AccessRole      string `json:"accessRole"`
				TimeZone        string `json:"timeZone"`
				Hidden          bool   `json:"hidden"`
			} `json:"items"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, err
		}
		for _, it := range payload.Items {
			if it.ID == "" || it.Hidden {
				continue
			}
			summary := strings.TrimSpace(it.Summary)
			if summary == "" {
				summary = it.ID
			}
			all = append(all, GoogleCalendarInfo{
				ID:              it.ID,
				Summary:         summary,
				Description:     strings.TrimSpace(it.Description),
				Primary:         it.Primary,
				BackgroundColor: it.BackgroundColor,
				AccessRole:      it.AccessRole,
				TimeZone:        it.TimeZone,
			})
		}
		pageToken = strings.TrimSpace(payload.NextPageToken)
		if pageToken == "" {
			break
		}
	}
	return all, nil
}

// FetchGoogleCalendarEvents reads upcoming events from the user's primary Google Calendar.
func (m *GoogleGmailManager) FetchGoogleCalendarEvents(ctx context.Context, accessToken string, days int) ([]CalendarEvent, error) {
	return m.FetchGoogleCalendarEventsForCalendars(ctx, accessToken, nil, days)
}

// FetchGoogleCalendarEventsForCalendars reads upcoming events across one or more Google Calendars
// with full nextPageToken pagination.
func (m *GoogleGmailManager) FetchGoogleCalendarEventsForCalendars(ctx context.Context, accessToken string, calendarIDs []string, days int) ([]CalendarEvent, error) {
	if days <= 0 {
		days = 60
	}
	if days > 180 {
		days = 180
	}
	targets := make([]string, 0, len(calendarIDs))
	seenCal := map[string]bool{}
	for _, cid := range calendarIDs {
		cid = strings.TrimSpace(cid)
		if cid != "" && !seenCal[cid] {
			seenCal[cid] = true
			targets = append(targets, cid)
		}
	}
	if len(targets) == 0 {
		targets = []string{"primary"}
	}

	now := time.Now().UTC()
	timeMin := now.Add(-7 * 24 * time.Hour).Format(time.RFC3339)
	timeMax := now.Add(time.Duration(days) * 24 * time.Hour).Format(time.RFC3339)

	var allEvents []CalendarEvent
	var firstErr error
	succeeded := 0

	for _, calID := range targets {
		pageToken := ""
		calOK := false
		for page := 0; page < 5; page++ {
			calURL := fmt.Sprintf("%s/calendar/v3/calendars/%s/events?singleEvents=true&orderBy=startTime&maxResults=100&timeMin=%s&timeMax=%s",
				m.calBase(), url.PathEscape(calID), url.QueryEscape(timeMin), url.QueryEscape(timeMax))
			if pageToken != "" {
				calURL += "&pageToken=" + url.QueryEscape(pageToken)
			}
			body, status, err := m.doGoogleGetWithRetry(ctx, accessToken, calURL, 4<<20)
			if err != nil {
				if firstErr == nil {
					if status > 0 {
						firstErr = fmt.Errorf("google_calendar_failed: status=%d", status)
					} else {
						firstErr = err
					}
				}
				break
			}
			var payload struct {
				NextPageToken string `json:"nextPageToken"`
				Items         []struct {
					ID          string `json:"id"`
					Summary     string `json:"summary"`
					Location    string `json:"location"`
					Description string `json:"description"`
					Status      string `json:"status"`
					Start       struct {
						DateTime string `json:"dateTime"`
						Date     string `json:"date"`
					} `json:"start"`
					End struct {
						DateTime string `json:"dateTime"`
						Date     string `json:"date"`
					} `json:"end"`
				} `json:"items"`
			}
			if err := json.Unmarshal(body, &payload); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				break
			}
			calOK = true
			for _, it := range payload.Items {
				if it.ID == "" {
					continue
				}
				var startT, endT time.Time
				allDay := false
				if it.Start.DateTime != "" {
					t, err := time.Parse(time.RFC3339, it.Start.DateTime)
					if err != nil {
						continue
					}
					startT = t.UTC()
					if it.End.DateTime != "" {
						if et, err := time.Parse(time.RFC3339, it.End.DateTime); err == nil {
							endT = et.UTC()
						}
					}
					if endT.IsZero() || !endT.After(startT) {
						endT = startT.Add(time.Hour)
					}
				} else if it.Start.Date != "" {
					t, err := time.Parse("2006-01-02", it.Start.Date)
					if err != nil {
						continue
					}
					allDay = true
					startT = t.UTC()
					if it.End.Date != "" {
						if et, err := time.Parse("2006-01-02", it.End.Date); err == nil {
							endT = et.UTC()
						}
					}
					if endT.IsZero() || !endT.After(startT) {
						endT = startT.Add(24 * time.Hour)
					}
				} else {
					continue
				}
				statusVal := it.Status
				if statusVal != "confirmed" && statusVal != "tentative" && statusVal != "cancelled" {
					statusVal = "confirmed"
				}
				title := strings.TrimSpace(it.Summary)
				if title == "" {
					title = "(未命名日程)"
				}
				uid := "gcal:" + it.ID
				if calID != "primary" {
					uid = "gcal:" + calID + ":" + it.ID
				}
				allEvents = append(allEvents, CalendarEvent{
					UID:         uid,
					Title:       title,
					Location:    strings.TrimSpace(it.Location),
					Description: strings.TrimSpace(it.Description),
					StartsAt:    startT,
					EndsAt:      endT,
					AllDay:      allDay,
					Status:      statusVal,
				})
			}
			pageToken = strings.TrimSpace(payload.NextPageToken)
			if pageToken == "" {
				break
			}
		}
		if calOK {
			succeeded++
		}
	}
	if succeeded == 0 && firstErr != nil {
		return nil, firstErr
	}
	return allEvents, nil
}

// MarkSelectedCalendars applies account preferences to the returned calendar list.
// The primary calendar is selected by default.
func (acc GoogleAccount) MarkSelectedCalendars(cals []GoogleCalendarInfo) {
	selected := map[string]bool{}
	for _, id := range acc.CalendarIDs {
		selected[id] = true
	}
	for i := range cals {
		if len(selected) == 0 {
			cals[i].Selected = cals[i].Primary
		} else {
			cals[i].Selected = selected[cals[i].ID] || (cals[i].Primary && selected["primary"])
		}
	}
}
