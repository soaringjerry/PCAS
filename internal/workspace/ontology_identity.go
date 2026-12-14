package workspace

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/soaringjerry/PCAS/internal/memory"
	"github.com/soaringjerry/PCAS/internal/workspace/graphintel"
)

// OntologyIdentity carries only current-version identity evidence.
type OntologyIdentity struct {
	ID, Kind, Name            string
	Claims                    int
	Aliases, Selectors, Roles []string
}

var (
	companySuffix    = regexp.MustCompile(`(?i)(?:[ ,，]+(?:incorporated|inc|limited|ltd|pty|corp(?:oration)?|llc|plc|co)\.?|(?:有限责任|股份有限|有限)公司)$`)
	organizationName = regexp.MustCompile(`(?i)(?:\b(?:university|bank|labs?|laborator(?:y|ies)|studios?)\b|大学|银行|实验室|工作室|公司|^[a-z0-9.-]+\.(?:com|ai|io)$)`)
)

// OntologyNameKey uses exact equality after case, whitespace and legal
// suffix normalization. Unresolved speaker references cannot identify twins.
func OntologyNameKey(name string) string {
	key := strings.ToLower(strings.Join(strings.Fields(name), " "))
	for {
		base := strings.TrimSpace(companySuffix.ReplaceAllString(key, ""))
		if base == key {
			break
		}
		key = base
	}
	if memory.AmbiguousEntityName(key) || IsGenericDeliverableName(key) {
		return ""
	}
	switch key {
	case "", "我", "我们", "本人", "用户", "用户本人", "你", "你们", "您", "发件人", "收件人", "寄件人", "发送者", "未解析主体", "未知", "某人", "对方", "ai 或工具（非用户）",
		"self", "owner", "user", "sender", "recipient", "i", "me", "we", "us", "you", "he", "she", "it", "they", "them", "unknown", "n/a", "null",
		"company", "organization", "university", "studio", "bank", "公司", "大学", "银行", "工作室":
		return ""
	}
	return key
}

func identityHints(e OntologyIdentity, kinds map[string]bool) {
	for _, name := range append([]string{e.Name}, e.Aliases...) {
		key := OntologyNameKey(name)
		if key == "" {
			continue
		}
		if companySuffix.MatchString(strings.TrimSpace(name)) || organizationName.MatchString(key) {
			kinds["organization"] = true
		}
		for _, selector := range e.Selectors {
			domain := selector[strings.LastIndex(selector, "@")+1:]
			if !graphintel.IsGenericEmailDomain(domain) && graphintel.DomainStem(domain) == strings.ReplaceAll(key, " ", "") {
				kinds["organization"] = true
			}
		}
	}
	for _, role := range e.Roles {
		switch role {
		case "organization", "person", "place", "topic":
			kinds[role] = true
		}
	}
}

// UnknownIdentityProposals never resolves a name with competing typed
// identities. For an untyped group, one unambiguous signal is required
// before either retyping or merging. Repetition alone is not identity proof.
func UnknownIdentityProposals(nodes []OntologyIdentity) []OntologyProposal {
	typed := map[string]map[string]OntologyIdentity{}
	groups := map[string][]OntologyIdentity{}
	for _, e := range nodes {
		key := OntologyNameKey(e.Name)
		if key == "" {
			continue
		}
		if e.Kind == "unknown" {
			groups[key] = append(groups[key], e)
			continue
		}
		if !ValidEntityKind(e.Kind) {
			continue
		}
		for _, name := range append([]string{e.Name}, e.Aliases...) {
			if k := OntologyNameKey(name); k != "" {
				if typed[k] == nil {
					typed[k] = map[string]OntologyIdentity{}
				}
				typed[k][e.ID] = e
			}
		}
	}
	var out []OntologyProposal
	for _, group := range groups {
		candidates := map[string]OntologyIdentity{}
		kinds := map[string]bool{}
		for _, e := range group {
			identityHints(e, kinds)
			for _, name := range append([]string{e.Name}, e.Aliases...) {
				for id, t := range typed[OntologyNameKey(name)] {
					candidates[id] = t
				}
			}
		}
		if len(candidates) > 1 || len(kinds) > 1 {
			continue
		}
		var keeper OntologyIdentity
		for _, t := range candidates {
			keeper = t
		}
		if keeper.ID != "" {
			if keeper.Kind == "area" || len(kinds) == 1 && !kinds[keeper.Kind] {
				continue
			}
		} else {
			if len(kinds) != 1 {
				continue
			}
			sort.Slice(group, func(i, j int) bool {
				if group[i].Claims != group[j].Claims {
					return group[i].Claims > group[j].Claims
				}
				return group[i].ID < group[j].ID
			})
			keeper = group[0]
			for kind := range kinds {
				keeper.Kind = kind
			}
			out = append(out, OntologyProposal{Action: "retype", SourceEntityID: keeper.ID, Payload: OntologyProposalPayload{NewType: keeper.Kind}, Confidence: 0.95,
				Reason: fmt.Sprintf("根据名称、域名或记忆中的提及角色，建议将「%s」定型为「%s」", keeper.Name, OntologyKindLabel(keeper.Kind))})
		}
		for _, e := range group {
			if e.ID == keeper.ID {
				continue
			}
			out = append(out, OntologyProposal{Action: "merge", SourceEntityID: e.ID, TargetEntityID: keeper.ID, Confidence: 0.96,
				Reason: fmt.Sprintf("「%s」与「%s」的名称或别名一致，建议合并到同一「%s」节点", e.Name, keeper.Name, OntologyKindLabel(keeper.Kind))})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Action != out[j].Action {
			return out[i].Action == "retype"
		}
		return out[i].SourceEntityID < out[j].SourceEntityID
	})
	return out
}
