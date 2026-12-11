package graphintel

import (
	"regexp"
	"sort"
	"strings"
)

// Public webmail / consumer email providers that must NEVER create org/domain links.
var genericEmailDomains = map[string]bool{
	"gmail.com": true, "googlemail.com": true, "outlook.com": true, "hotmail.com": true,
	"live.com": true, "msn.com": true, "icloud.com": true, "me.com": true, "mac.com": true,
	"yahoo.com": true, "yahoo.co.jp": true, "yahoo.com.au": true,
	"qq.com": true, "foxmail.com": true, "163.com": true, "126.com": true,
	"sina.com": true, "sohu.com": true, "aliyun.com": true, "yeah.net": true,
	"proton.me": true, "protonmail.com": true, "fastmail.com": true, "aol.com": true,
	"noreply.github.com": true, "users.noreply.github.com": true,
	"github.com": true, "google.com": true, "linkedin.com": true, "facebookmail.com": true,
	"notifications.google.com": true, "calendar.google.com": true,
}

var (
	emailAddrRe       = regexp.MustCompile(`(?i)\b([a-z0-9._%+\-]+)@([a-z0-9.\-]+\.[a-z]{2,18})\b`)
	namedEmailRe      = regexp.MustCompile(`(?i)(?:^|[\n,;:]\s*)(?:from|to|cc|reply-to|sender|发件人|收件人)?\s*[:：]?\s*"?([^"<>\r\n@,;]{2,48})"?\s*<\s*([a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,18})\s*>`)
	courseCodeSelRe   = regexp.MustCompile(`\b([A-Z]{3,4}[0-9]{4,5})\b`)
	urlHostRe         = regexp.MustCompile(`(?i)\bhttps?://([a-z0-9.\-]+\.[a-z]{2,18})(?::\d+)?(?:/|\b)`)
	nonAlnumCompactRe = regexp.MustCompile(`[^a-z0-9]+`)
)

// SourceHeaderCandidate represents one source scanned for deterministic hard selectors.
type SourceHeaderCandidate struct {
	SourceID        string
	Connector       string
	Title           string
	Body            string
	ConversationKey string
	EntityIDs       []string
}

// EntityRef is minimal entity metadata used for deterministic hard-selector resolution.
type EntityRef struct {
	ID      string
	Kind    string
	Name    string
	Aliases []string
}

// SelectorRelation is a deterministic zero-LLM edge derived from hard selectors.
type SelectorRelation struct {
	FromEntityID string
	ToEntityID   string
	RelationType string
	Label        string
	Confidence   float64
	SourceIDs    []string
	SelectorKind string
	SelectorVal  string
}

// NormalizeDomain strips leading www./mail./subdomains to get a clean registrable-like org stem.
func NormalizeDomain(domain string) string {
	d := strings.ToLower(strings.TrimSpace(domain))
	d = strings.TrimPrefix(d, "www.")
	d = strings.TrimPrefix(d, "mail.")
	d = strings.TrimPrefix(d, "email.")
	d = strings.TrimPrefix(d, "mg.")
	d = strings.TrimPrefix(d, "notifications.")
	d = strings.TrimPrefix(d, "support.")
	d = strings.TrimPrefix(d, "app.")
	return d
}

// DomainStem extracts the core brand stem from a non-generic domain (e.g. "speechmatics.com" -> "speechmatics").
func DomainStem(domain string) string {
	d := NormalizeDomain(domain)
	if d == "" || genericEmailDomains[d] {
		return ""
	}
	parts := strings.Split(d, ".")
	if len(parts) < 2 {
		return ""
	}
	// Handle 2-part ccTLD suffixes like .com.au / .edu.au / .co.uk / .com.cn.
	last := parts[len(parts)-1]
	secondLast := parts[len(parts)-2]
	if len(parts) >= 3 && len(last) == 2 && (secondLast == "com" || secondLast == "co" || secondLast == "edu" || secondLast == "org" || secondLast == "gov" || secondLast == "net" || secondLast == "ac") {
		return parts[len(parts)-3]
	}
	return secondLast
}

// IsGenericEmailDomain reports whether domain is a consumer webmail / bulk platform domain.
func IsGenericEmailDomain(domain string) bool {
	d := NormalizeDomain(domain)
	if d == "" || genericEmailDomains[d] {
		return true
	}
	for g := range genericEmailDomains {
		if strings.HasSuffix(d, "."+g) {
			return true
		}
	}
	return false
}

func compactAlphaNum(s string) string {
	return nonAlnumCompactRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), "")
}

// ExtractSelectorsAndLinks scans sources and entities purely deterministically
// (zero LLM calls) to build entity_selectors rows and high-confidence selector edges.
func ExtractSelectorsAndLinks(entities []EntityRef, sources []SourceHeaderCandidate) ([]SelectorRecord, []SelectorRelation) {
	if len(entities) == 0 || len(sources) == 0 {
		return nil, nil
	}

	byID := make(map[string]EntityRef, len(entities))
	byCompactName := map[string][]string{}
	byWordStem := map[string][]string{}

	addLookup := func(e EntityRef, raw string) {
		c := compactAlphaNum(raw)
		if len(c) >= 3 {
			byCompactName[c] = appendUnique(byCompactName[c], e.ID)
		}
		for _, tok := range strings.Fields(strings.ToLower(raw)) {
			tc := compactAlphaNum(tok)
			if len(tc) >= 4 {
				byWordStem[tc] = appendUnique(byWordStem[tc], e.ID)
			}
		}
	}
	for _, e := range entities {
		if !ValidGraphEntityKind(e.Kind) {
			continue
		}
		byID[e.ID] = e
		addLookup(e, e.Name)
		for _, a := range e.Aliases {
			addLookup(e, a)
		}
	}

	type selKey struct {
		eid  string
		kind string
		val  string
	}
	selectors := map[selKey]SelectorRecord{}
	addSel := func(eid, kind, val, sourceID string, conf float64) {
		val = strings.ToLower(strings.TrimSpace(val))
		if eid == "" || val == "" || len(val) > 256 {
			return
		}
		k := selKey{eid: eid, kind: kind, val: val}
		if prev, ok := selectors[k]; ok {
			if conf > prev.Confidence {
				prev.Confidence = conf
				selectors[k] = prev
			}
			return
		}
		selectors[k] = SelectorRecord{
			EntityID:      eid,
			SelectorKind:  kind,
			SelectorValue: val,
			SourceID:      sourceID,
			Confidence:    conf,
		}
	}

	// Track which entities share non-generic domains and email headers per source.
	type relKey struct {
		from string
		to   string
		rel  string
	}
	relMap := map[relKey]*SelectorRelation{}
	addRel := func(fromID, toID, relType, label, selKind, selVal, sourceID string, conf float64) {
		if fromID == "" || toID == "" || fromID == toID {
			return
		}
		rk := relKey{from: fromID, to: toID, rel: relType}
		cur := relMap[rk]
		if cur == nil {
			cur = &SelectorRelation{
				FromEntityID: fromID,
				ToEntityID:   toID,
				RelationType: relType,
				Label:        label,
				Confidence:   conf,
				SelectorKind: selKind,
				SelectorVal:  selVal,
			}
			relMap[rk] = cur
		} else if conf > cur.Confidence {
			cur.Confidence = conf
		}
		if sourceID != "" && len(cur.SourceIDs) < 8 {
			cur.SourceIDs = appendUnique(cur.SourceIDs, sourceID)
		}
	}

	// Index org/project entities by domain stem for direct domain matching (e.g. "speechmatics.com" -> Speechmatics, "coyume.com" -> COYUME).
	orgByDomainStem := map[string][]string{}
	for _, e := range byID {
		if e.Kind != "organization" && e.Kind != "project" && e.Kind != "topic" {
			continue
		}
		c := compactAlphaNum(e.Name)
		if len(c) >= 4 {
			orgByDomainStem[c] = appendUnique(orgByDomainStem[c], e.ID)
		}
		for _, a := range e.Aliases {
			ca := compactAlphaNum(a)
			if len(ca) >= 4 {
				orgByDomainStem[ca] = appendUnique(orgByDomainStem[ca], e.ID)
			}
		}
	}

	for _, src := range sources {
		head := src.Body
		if len(head) > 4000 {
			head = head[:4000]
		}
		combined := src.Title + "\n" + head

		// 1. Parse named email headers: "Ka Yee Lafee Lo <ka.yee@speechmatics.com>".
		personDomainsInSource := map[string][]string{} // personID -> domains
		orgsInSource := map[string]bool{}
		for _, eid := range src.EntityIDs {
			if e, ok := byID[eid]; ok && (e.Kind == "organization" || e.Kind == "project") {
				orgsInSource[eid] = true
			}
		}

		for _, m := range namedEmailRe.FindAllStringSubmatch(combined, 12) {
			dispName := strings.TrimSpace(m[1])
			email := strings.ToLower(strings.TrimSpace(m[2]))
			at := strings.LastIndex(email, "@")
			if at <= 0 {
				continue
			}
			domain := NormalizeDomain(email[at+1:])
			stem := DomainStem(domain)
			dispCompact := compactAlphaNum(dispName)

			// Match display name to a known person entity.
			var matchedPersons []string
			if ids := byCompactName[dispCompact]; len(ids) > 0 {
				for _, id := range ids {
					if byID[id].Kind == "person" {
						matchedPersons = appendUnique(matchedPersons, id)
					}
				}
			}
			// Fallback: check source-linked person entities whose name matches display name tokens.
			if len(matchedPersons) == 0 && len(dispCompact) >= 4 {
				for _, eid := range src.EntityIDs {
					e, ok := byID[eid]
					if !ok || e.Kind != "person" {
						continue
					}
					ec := compactAlphaNum(e.Name)
					if ec != "" && (strings.Contains(dispCompact, ec) || strings.Contains(ec, dispCompact)) {
						matchedPersons = appendUnique(matchedPersons, eid)
					}
				}
			}
			for _, pid := range matchedPersons {
				addSel(pid, "email_address", email, src.SourceID, 0.98)
				if !IsGenericEmailDomain(domain) {
					addSel(pid, "email_domain", domain, src.SourceID, 0.95)
					personDomainsInSource[pid] = appendUnique(personDomainsInSource[pid], domain)
				}
			}
			if stem != "" && !IsGenericEmailDomain(domain) {
				for _, oid := range orgByDomainStem[stem] {
					addSel(oid, "email_domain", domain, src.SourceID, 0.96)
					orgsInSource[oid] = true
					for _, pid := range matchedPersons {
						addRel(pid, oid, "represents", "邮箱域名归属 (@"+domain+")", "email_domain", domain, src.SourceID, 0.95)
					}
				}
			}
		}

		// 2. Parse bare email addresses in source text (e.g. "向 yifan@coyume.com 充值 2,000 credits").
		domainsInSource := map[string]bool{}
		for _, m := range emailAddrRe.FindAllStringSubmatch(combined, 16) {
			localPart := strings.ToLower(m[1])
			domain := NormalizeDomain(m[2])
			if IsGenericEmailDomain(domain) {
				continue
			}
			domainsInSource[domain] = true
			stem := DomainStem(domain)
			if stem == "" {
				continue
			}
			matchedOrgs := orgByDomainStem[stem]
			for _, oid := range matchedOrgs {
				addSel(oid, "email_domain", domain, src.SourceID, 0.94)
				orgsInSource[oid] = true
			}
			// Match local part against person entities in this source (e.g. "yifan" or "kayee").
			localCompact := compactAlphaNum(localPart)
			if len(localCompact) >= 3 {
				for _, eid := range src.EntityIDs {
					e, ok := byID[eid]
					if !ok || e.Kind != "person" {
						continue
					}
					ec := compactAlphaNum(e.Name)
					if len(ec) >= 3 && (strings.HasPrefix(ec, localCompact) || strings.Contains(ec, localCompact)) {
						addSel(eid, "email_address", localPart+"@"+domain, src.SourceID, 0.90)
						addSel(eid, "email_domain", domain, src.SourceID, 0.88)
					}
				}
			}
		}

		// 3. Cross-link distinct organizations/projects that co-appear via verified domains in the same email/thread.
		if len(orgsInSource) >= 2 && len(orgsInSource) <= 5 && len(domainsInSource) >= 1 {
			orgList := make([]string, 0, len(orgsInSource))
			for oid := range orgsInSource {
				orgList = append(orgList, oid)
			}
			sort.Strings(orgList)
			for i := 0; i < len(orgList); i++ {
				for j := i + 1; j < len(orgList); j++ {
					a, b := byID[orgList[i]], byID[orgList[j]]
					// Connect org <-> project or org <-> org mentioned in the same domain-verified email.
					if (a.Kind == "organization" && b.Kind == "project") || (a.Kind == "project" && b.Kind == "organization") || (a.Kind == "organization" && b.Kind == "organization") {
						from, to := a.ID, b.ID
						rel := "related_to"
						label := "同邮件域协作往来"
						if a.Kind == "project" && b.Kind == "organization" {
							rel = "uses"
							label = "邮件往来关联机构"
						} else if a.Kind == "organization" && b.Kind == "project" {
							from, to = b.ID, a.ID
							rel = "uses"
							label = "邮件往来关联机构"
						}
						addRel(from, to, rel, label, "gmail_thread", src.ConversationKey, src.SourceID, 0.86)
					}
				}
			}
		}

		// 4. Course codes (e.g. SCI1000, PSY2041) & Gmail threads as selectors.
		if strings.HasPrefix(src.ConversationKey, "gmail-thread:") && len(src.EntityIDs) >= 2 && len(src.EntityIDs) <= 8 {
			for _, eid := range src.EntityIDs {
				if _, ok := byID[eid]; ok {
					addSel(eid, "gmail_thread", src.ConversationKey, src.SourceID, 0.90)
				}
			}
		}
		for _, m := range courseCodeSelRe.FindAllStringSubmatch(combined, 8) {
			code := strings.ToUpper(m[1])
			codeCompact := compactAlphaNum(code)
			for _, eid := range src.EntityIDs {
				e, ok := byID[eid]
				if !ok {
					continue
				}
				if strings.Contains(compactAlphaNum(e.Name), codeCompact) {
					addSel(eid, "course_code", code, src.SourceID, 0.96)
				}
			}
		}
		for _, m := range urlHostRe.FindAllStringSubmatch(combined, 6) {
			host := NormalizeDomain(m[1])
			stem := DomainStem(host)
			if stem == "" {
				continue
			}
			for _, oid := range orgByDomainStem[stem] {
				addSel(oid, "url_host", host, src.SourceID, 0.85)
			}
		}
	}

	// 5. Cross-source domain join: link any person & org/project sharing the SAME non-generic email_domain across ANY sources!
	domainEntities := map[string][]SelectorRecord{}
	for _, sr := range selectors {
		if sr.SelectorKind == "email_domain" {
			domainEntities[sr.SelectorValue] = append(domainEntities[sr.SelectorValue], sr)
		}
	}
	for dom, list := range domainEntities {
		if len(list) < 2 || len(list) > 12 {
			continue
		}
		for _, a := range list {
			ea, okA := byID[a.EntityID]
			if !okA {
				continue
			}
			for _, b := range list {
				if a.EntityID == b.EntityID {
					continue
				}
				eb, okB := byID[b.EntityID]
				if !okB {
					continue
				}
				if ea.Kind == "person" && (eb.Kind == "organization" || eb.Kind == "project") {
					addRel(ea.ID, eb.ID, "represents", "同企业域名 (@"+dom+")", "email_domain", dom, a.SourceID, 0.94)
				}
			}
		}
	}

	outSel := make([]SelectorRecord, 0, len(selectors))
	for _, s := range selectors {
		outSel = append(outSel, s)
	}
	sort.Slice(outSel, func(i, j int) bool {
		if outSel[i].EntityID != outSel[j].EntityID {
			return outSel[i].EntityID < outSel[j].EntityID
		}
		if outSel[i].SelectorKind != outSel[j].SelectorKind {
			return outSel[i].SelectorKind < outSel[j].SelectorKind
		}
		return outSel[i].SelectorValue < outSel[j].SelectorValue
	})

	outRel := make([]SelectorRelation, 0, len(relMap))
	for _, r := range relMap {
		outRel = append(outRel, *r)
	}
	sort.Slice(outRel, func(i, j int) bool {
		if outRel[i].Confidence != outRel[j].Confidence {
			return outRel[i].Confidence > outRel[j].Confidence
		}
		if outRel[i].FromEntityID != outRel[j].FromEntityID {
			return outRel[i].FromEntityID < outRel[j].FromEntityID
		}
		return outRel[i].ToEntityID < outRel[j].ToEntityID
	})

	return outSel, outRel
}

func appendUnique(slice []string, v string) []string {
	for _, x := range slice {
		if x == v {
			return slice
		}
	}
	return append(slice, v)
}
