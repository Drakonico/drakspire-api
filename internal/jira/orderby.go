package jira

import "strings"

// ExtractOrderBy returns the trailing top-level ORDER BY clause expression from a JQL query
// (without the "ORDER BY" keywords), ignoring occurrences inside quotes or parentheses.
// It returns an empty string if no top-level ORDER BY clause is present.
func ExtractOrderBy(jql string) string {
	n := len(jql)
	inSingle := false
	inDouble := false
	escaped := false
	depth := 0
	lastOrderIdx := -1
	orderExprStart := -1

	for i := 0; i < n; i++ {
		ch := jql[i]

		if escaped {
			escaped = false
			continue
		}
		if (inSingle || inDouble) && ch == '\\' {
			escaped = true
			continue
		}
		if !inDouble && ch == '\'' {
			inSingle = !inSingle
			continue
		}
		if !inSingle && ch == '"' {
			inDouble = !inDouble
			continue
		}
		if inSingle || inDouble {
			continue
		}

		if ch == '(' {
			depth++
			continue
		}
		if ch == ')' {
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth != 0 {
			continue
		}

		if end, ok := matchOrderByAt(jql, i); ok {
			lastOrderIdx = i
			orderExprStart = end
		}
	}

	if lastOrderIdx == -1 {
		return ""
	}
	return strings.TrimSpace(jql[orderExprStart:])
}

func matchOrderByAt(s string, idx int) (int, bool) {
	if idx > 0 && isIdentChar(s[idx-1]) {
		return 0, false
	}
	rest := s[idx:]
	if len(rest) < 8 {
		return 0, false
	}
	if !strings.EqualFold(rest[:5], "order") {
		return 0, false
	}
	j := 5
	if j >= len(rest) || !isSpace(rest[j]) {
		return 0, false
	}
	for j < len(rest) && isSpace(rest[j]) {
		j++
	}
	if len(rest)-j < 2 || !strings.EqualFold(rest[j:j+2], "by") {
		return 0, false
	}
	j += 2
	if j < len(rest) && isIdentChar(rest[j]) {
		return 0, false
	}
	return idx + j, true
}

func isIdentChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func isSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}
