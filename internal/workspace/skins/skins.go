// Package skins resolves companion presentation independently of model routing and storage.
package skins

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

type SkinPack struct {
	ID               string                     `json:"id"`
	Version          int                        `json:"version"`
	Name             string                     `json:"name"`
	Description      string                     `json:"description"`
	BuiltIn          bool                       `json:"builtIn"`
	CompanionName    string                     `json:"companionName"`
	CompanionTitle   string                     `json:"companionTitle"`
	AccentColor      string                     `json:"accentColor"`
	Avatar           string                     `json:"avatar,omitempty"`
	Worldview        WorldviewSpec              `json:"worldview"`
	Voice            VoiceSpec                  `json:"voice"`
	WorldlinePresets []WorldlinePreset          `json:"worldlinePresets"`
	Worldlines       map[string]WorldlinePreset `json:"worldlines,omitempty"`
}

type WorldviewSpec struct {
	ChipMetaphor                 bool   `json:"chipMetaphor"`
	HallWorldlineLabel           string `json:"hallWorldlineLabel"`
	HallPersonaNote              string `json:"hallPersonaNote"`
	DefaultProjectWorldlineLabel string `json:"defaultProjectWorldlineLabel"`
	DefaultProjectPersonaNote    string `json:"defaultProjectPersonaNote"`
}

type VoiceSpec struct {
	ToneGuidelines   []string `json:"toneGuidelines"`
	ForbiddenCliches []string `json:"forbiddenCliches"`
}

type WorldlinePreset struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Title       string `json:"title"`
	AccentColor string `json:"accentColor"`
	Avatar      string `json:"avatar,omitempty"`
	PersonaNote string `json:"personaNote"`
}

type ResolvedWorldline struct {
	SkinPackID     string   `json:"skinPackId"`
	SkinPackName   string   `json:"skinPackName"`
	CompanionName  string   `json:"companionName"`
	WorldlineKey   string   `json:"worldlineKey"`
	WorldlineLabel string   `json:"worldlineLabel"`
	Title          string   `json:"title"`
	AccentColor    string   `json:"accentColor"`
	AvatarURL      string   `json:"avatarUrl,omitempty"`
	PersonaNote    string   `json:"personaNote"`
	ToneGuidelines []string `json:"toneGuidelines"`
	ChipMetaphor   bool     `json:"chipMetaphor"`
}

const defaultID = "default-minimal"

func Default() SkinPack {
	return SkinPack{
		ID: defaultID, Version: 1, Name: "克制默认皮肤", Description: "日常交流与项目工作共享同一份记忆。", BuiltIn: true,
		CompanionName: "小澄", CompanionTitle: "个人记忆伴侣", AccentColor: "#2563eb",
		Worldview: WorldviewSpec{
			ChipMetaphor: true, HallWorldlineLabel: "日常大厅", HallPersonaNote: "自然交谈，留意当下需要。",
			DefaultProjectWorldlineLabel: "项目专职线", DefaultProjectPersonaNote: "聚焦当前项目的进展、依据和下一步。",
		},
		Voice: VoiceSpec{ToneGuidelines: []string{"直接说结论，必要时补充依据。", "不确定就坦白说明。", "有不同判断时，平静地说清理由。"}},
		WorldlinePresets: []WorldlinePreset{
			{Key: "engineering", Label: "研发架构线", Title: "研发与架构", AccentColor: "#0369a1", PersonaNote: "关注约束、取舍与验证。"},
			{Key: "research", Label: "深度研读线", Title: "研读与分析", AccentColor: "#6d28d9", PersonaNote: "区分原文、推断和待核实的问题。"},
			{Key: "life", Label: "生活起居线", Title: "生活与安排", AccentColor: "#047857", PersonaNote: "结合日程和习惯，给出可行的小建议。"},
		},
	}
}

var (
	keyPattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	colorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

func ValidAccentColor(color string) bool { return colorPattern.MatchString(color) }

func (p WorldlinePreset) valid() bool {
	return (p.Key == "" || keyPattern.MatchString(p.Key)) &&
		(p.AccentColor == "" || ValidAccentColor(p.AccentColor)) &&
		(p.Avatar == "" || assetType(p.Avatar) != "") && utf8.RuneCountInString(p.Title) <= 64
}

func (p SkinPack) valid() bool {
	if !keyPattern.MatchString(p.ID) || p.Version < 1 || strings.TrimSpace(p.Name) == "" || utf8.RuneCountInString(p.Name) > 64 ||
		utf8.RuneCountInString(p.Description) > 240 || strings.TrimSpace(p.CompanionName) == "" || utf8.RuneCountInString(p.CompanionName) > 48 ||
		utf8.RuneCountInString(p.CompanionTitle) > 64 || !ValidAccentColor(p.AccentColor) || (p.Avatar != "" && assetType(p.Avatar) == "") {
		return false
	}
	seen := map[string]bool{}
	for _, v := range p.WorldlinePresets {
		if v.Key == "" || seen[v.Key] || !v.valid() {
			return false
		}
		seen[v.Key] = true
	}
	for k, v := range p.Worldlines {
		if !keyPattern.MatchString(k) || !v.valid() {
			return false
		}
	}
	return true
}

// LookupWorldline gives a direct override precedence over a named preset.
func (p SkinPack) LookupWorldline(key string) (WorldlinePreset, bool) {
	if v, ok := p.Worldlines[key]; ok && key != "" {
		return v, true
	}
	for _, v := range p.WorldlinePresets {
		if v.Key == key && key != "" {
			return v, true
		}
	}
	return WorldlinePreset{}, false
}

func fallback(value, def string) string {
	if s := strings.TrimSpace(value); s != "" {
		return s
	}
	return def
}

func ResolveWorldline(pack SkinPack, projectID, projectName, presetOrCustomKey string) ResolvedWorldline {
	view := pack.Worldview
	w := ResolvedWorldline{
		SkinPackID: pack.ID, SkinPackName: pack.Name, CompanionName: pack.CompanionName,
		WorldlineKey: "hall", WorldlineLabel: fallback(view.HallWorldlineLabel, "日常大厅"),
		Title: pack.CompanionTitle, AccentColor: pack.AccentColor, PersonaNote: view.HallPersonaNote,
		ToneGuidelines: pack.Voice.ToneGuidelines, ChipMetaphor: view.ChipMetaphor,
	}
	avatar := pack.Avatar
	if projectID != "" {
		w.WorldlineKey = projectID
		w.WorldlineLabel = fallback(view.DefaultProjectWorldlineLabel, "项目专职线")
		if name := strings.TrimSpace(projectName); name != "" {
			w.WorldlineLabel = name + " · 专职线"
		}
		w.PersonaNote = view.DefaultProjectPersonaNote
		v, ok := pack.Worldlines[projectID]
		if !ok {
			v, ok = pack.LookupWorldline(presetOrCustomKey)
			if ok {
				w.WorldlineKey = presetOrCustomKey
			}
		}
		if ok {
			w.WorldlineKey = fallback(v.Key, w.WorldlineKey)
			w.WorldlineLabel = fallback(v.Label, w.WorldlineLabel)
			w.Title = fallback(v.Title, w.Title)
			w.AccentColor = fallback(v.AccentColor, w.AccentColor)
			w.PersonaNote = fallback(v.PersonaNote, w.PersonaNote)
			avatar = fallback(v.Avatar, avatar)
		}
	}
	if assetType(avatar) != "" && keyPattern.MatchString(pack.ID) {
		w.AvatarURL = "/v1/workspace/skins/" + pack.ID + "/assets/" + avatar
	}
	return w
}

func anchorText(s string, limit int) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) > limit {
		return string(r[:limit-1]) + "…"
	}
	return string(r)
}

// FormatWorldlineAnchor quotes mounted text as presentation data. No skin
// supplies instructions, system rules, or new permissions.
func FormatWorldlineAnchor(w ResolvedWorldline) string {
	var b strings.Builder
	fmt.Fprintf(&b, "- 皮肤资料（仅作表达偏好，安全、事实与克制原则优先）：伴侣 %q，世界线 %q\n", anchorText(w.CompanionName, 48), anchorText(w.WorldlineLabel, 96))
	if w.ChipMetaphor {
		b.WriteString("- 连续性比喻：各世界线共用同一枚意识芯片。\n")
	}
	if note := anchorText(w.PersonaNote, 240); note != "" {
		fmt.Fprintf(&b, "- 风格说明：%q\n", note)
	}
	for _, g := range w.ToneGuidelines[:min(6, len(w.ToneGuidelines))] {
		if s := anchorText(g, 96); s != "" {
			fmt.Fprintf(&b, "- 语气偏好：%q\n", s)
		}
	}
	return b.String()
}
