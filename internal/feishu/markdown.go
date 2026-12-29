package feishu

import "regexp"

// Detect formatting without rewriting the message. Feishu parses the original
// Markdown. Keep ordinary prose, identifiers and bare URLs on the text path.
var markdownMarkers = []*regexp.Regexp{
	// Headings, quotes, lists, fenced code, thematic breaks and GFM tables.
	regexp.MustCompile("(?m)^ {0,3}(?:#{1,6}[ \\t]+|>[ \\t]+|(?:[-+*]|[0-9]{1,9}[.)])[ \\t]+|```|~~~)"),
	regexp.MustCompile(`(?m)^ {0,3}(?:-{3,}|\*{3,}|_{3,}|\|?\s*:?-+:?[ \t]*(?:\|[ \t]*:?-+:?[ \t]*)+\|?)[ \t]*\r?$`),
	// Links, inline code, emphasis and strikethrough. Avoid treating words
	// such as snake_case_name or arithmetic like "2 * 3 * 4" as formatting.
	regexp.MustCompile(`(^|[^\\])\[[^\]\r\n]*\](?:\([^)\r\n]+\)|\[[^\]\r\n]*\])`),
	regexp.MustCompile("(^|[^\\\\])`[^`\\r\\n]+`"),
	regexp.MustCompile(`(^|[^\\])(?:\*\*[^*\s][^*\r\n]*\*\*|\*[^*\s](?:[^*\r\n]*[^*\s])?\*|~~[^~\s][^~\r\n]*~~)`),
	regexp.MustCompile(`(^|[^\\\w])(?:__[^_\s][^_\r\n]*__|_[^_\s](?:[^_\r\n]*[^_\s])?_)(?:$|[^\w])`),
}

func messageContent(text string) (string, any) {
	for _, marker := range markdownMarkers {
		if marker.MatchString(text) {
			// A single md element must occupy its own paragraph.
			return "post", map[string]any{
				"zh_cn": map[string]any{
					"content": [][]map[string]string{{{"tag": "md", "text": text}}},
				},
			}
		}
	}
	return "text", map[string]string{"text": text}
}
