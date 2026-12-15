package teamtools

import "strings"

// NormalizeSourceSearchQuery recognizes channel names only alongside a stream
// marker. The account's stored X titles use the same markers in every locale.
func NormalizeSourceSearchQuery(query, connector string) (string, string) {
	query, connector = strings.TrimSpace(query), strings.TrimSpace(connector)
	if connector != "" && connector != "x" {
		return query, connector
	}
	terms := strings.Fields(query)
	keep := terms[:0]
	channel, stream := false, false
	for _, term := range terms {
		switch strings.ToLower(strings.Trim(term, `"'()`)) {
		case "x", "twitter", "推特":
			channel = true
			continue
		case "点赞", "收藏", "推文", "转推", "公开推文":
			stream = true
		case "likes":
			term, stream = "点赞", true
		case "bookmarks":
			term, stream = "收藏", true
		}
		keep = append(keep, term)
	}
	if stream && (channel || connector == "x") {
		return strings.Join(keep, " "), "x"
	}
	return query, connector
}
