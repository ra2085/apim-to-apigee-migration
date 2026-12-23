// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package extract

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
)

// SafeID rejects empty values, traversal segments, separators, and null bytes.
func SafeID(id string) error {
	if id == "" {
		return errors.New("identifier must not be empty")
	}
	if id == "." || id == ".." {
		return fmt.Errorf("invalid identifier %q", id)
	}
	if strings.ContainsAny(id, "/\\\x00") || strings.Contains(id, "..") {
		return fmt.Errorf("identifier %q contains disallowed path characters", id)
	}
	return nil
}

// NormalizePolicyXML converts Azure APIM rawxml policy documents into strict
// XML 1.0 by escaping XML-reserved characters strictly inside balanced C#
// expressions (@(...) and @{...}). It fails closed on unterminated expressions,
// strings, or comments so malformed input never silently drops downstream tags.
// Documents that are already valid XML 1.0 are returned unchanged.
func NormalizePolicyXML(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if isValidXML(trimmed) {
		return trimmed, nil
	}
	normalized, err := escapeRawXMLCSharp(trimmed)
	if err != nil {
		return "", err
	}
	if !isValidXML(normalized) {
		return "", errors.New("policy XML remains invalid after escaping C# expressions")
	}
	return normalized, nil
}

func isValidXML(s string) bool {
	dec := xml.NewDecoder(strings.NewReader(s))
	dec.Strict = true
	for {
		if _, err := dec.Token(); err != nil {
			return errors.Is(err, io.EOF)
		}
	}
}

func escapeRawXMLCSharp(s string) (string, error) {
	var out bytes.Buffer
	out.Grow(len(s) + 64)

	n := len(s)
	i := 0
	inTag := false

	for i < n {
		if !inTag {
			// Preserve XML comments verbatim.
			if strings.HasPrefix(s[i:], "<!--") {
				end := strings.Index(s[i+4:], "-->")
				if end < 0 {
					return "", errors.New("unterminated XML comment in policy")
				}
				out.WriteString(s[i : i+4+end+3])
				i += 4 + end + 3
				continue
			}
			// Preserve CDATA sections verbatim.
			if strings.HasPrefix(s[i:], "<![CDATA[") {
				end := strings.Index(s[i+9:], "]]>")
				if end < 0 {
					return "", errors.New("unterminated CDATA section in policy")
				}
				out.WriteString(s[i : i+9+end+3])
				i += 9 + end + 3
				continue
			}
			// Handle C# policy expression in element text: @(...) or @{...}
			if s[i] == '@' && i+1 < n && (s[i+1] == '(' || s[i+1] == '{') && (i == 0 || s[i-1] != '@') {
				expr, nextIdx, err := scanCSharpExpr(s, i)
				if err != nil {
					return "", err
				}
				writeEscapedExpr(&out, expr, 0)
				i = nextIdx
				continue
			}
			if s[i] == '<' {
				inTag = true
			}
			out.WriteByte(s[i])
			i++
			continue
		}

		// Inside an XML start/end/PI tag.
		ch := s[i]
		if ch == '"' || ch == '\'' {
			quote := ch
			out.WriteByte(quote)
			i++
			closed := false
			for i < n {
				if s[i] == '@' && i+1 < n && (s[i+1] == '(' || s[i+1] == '{') && (i == 0 || s[i-1] != '@') {
					expr, nextIdx, err := scanCSharpExpr(s, i)
					if err != nil {
						return "", err
					}
					writeEscapedExpr(&out, expr, quote)
					i = nextIdx
					continue
				}
				if s[i] == quote {
					out.WriteByte(quote)
					i++
					closed = true
					break
				}
				out.WriteByte(s[i])
				i++
			}
			if !closed {
				return "", errors.New("unterminated XML attribute in policy")
			}
			continue
		}
		if ch == '>' {
			inTag = false
		}
		out.WriteByte(ch)
		i++
	}
	if inTag {
		return "", errors.New("unterminated XML tag in policy")
	}
	return out.String(), nil
}

// scanCSharpExpr scans a balanced @(...) or @{...} expression starting at start,
// respecting C# comments, char literals, normal strings, verbatim strings (@"..."),
// and interpolated strings ($"...", @$"...", $@"...").
func scanCSharpExpr(s string, start int) (string, int, error) {
	open := s[start+1]
	var closeCh byte = ')'
	if open == '{' {
		closeCh = '}'
	}
	depth := 1
	i := start + 2
	n := len(s)

	for i < n {
		// Line comment
		if s[i] == '/' && i+1 < n && s[i+1] == '/' {
			nl := strings.IndexByte(s[i+2:], '\n')
			if nl < 0 {
				return "", 0, fmt.Errorf("unterminated C# line comment inside policy expression at offset %d", start)
			}
			i += 2 + nl + 1
			continue
		}
		// Block comment
		if s[i] == '/' && i+1 < n && s[i+1] == '*' {
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return "", 0, fmt.Errorf("unterminated C# block comment inside policy expression at offset %d", start)
			}
			i += 2 + end + 2
			continue
		}
		// Verbatim / interpolated verbatim string: @"...", @$"...", $@"..."
		if (s[i] == '@' && i+1 < n && s[i+1] == '"') ||
			(s[i] == '@' && i+2 < n && s[i+1] == '$' && s[i+2] == '"') ||
			(s[i] == '$' && i+2 < n && s[i+1] == '@' && s[i+2] == '"') {
			q := i + 1
			if s[q] != '"' {
				q++
			}
			next, err := scanVerbatimString(s, q)
			if err != nil {
				return "", 0, err
			}
			i = next
			continue
		}
		// Interpolated string $"..."
		if s[i] == '$' && i+1 < n && s[i+1] == '"' {
			next, err := scanQuotedString(s, i+1, true)
			if err != nil {
				return "", 0, err
			}
			i = next
			continue
		}
		// Regular string "..."
		if s[i] == '"' {
			next, err := scanQuotedString(s, i, false)
			if err != nil {
				return "", 0, err
			}
			i = next
			continue
		}
		// Char literal '...'
		if s[i] == '\'' {
			next, err := scanCharLiteral(s, i)
			if err != nil {
				return "", 0, err
			}
			i = next
			continue
		}
		if s[i] == open {
			depth++
		} else if s[i] == closeCh {
			depth--
			if depth == 0 {
				return s[start : i+1], i + 1, nil
			}
		}
		i++
	}
	return "", 0, fmt.Errorf("unterminated C# policy expression starting at offset %d", start)
}

func scanVerbatimString(s string, quoteIdx int) (int, error) {
	i := quoteIdx + 1
	n := len(s)
	for i < n {
		if s[i] == '"' {
			if i+1 < n && s[i+1] == '"' {
				i += 2
				continue
			}
			return i + 1, nil
		}
		i++
	}
	return 0, fmt.Errorf("unterminated C# verbatim string at offset %d", quoteIdx)
}

func scanQuotedString(s string, quoteIdx int, interpolated bool) (int, error) {
	i := quoteIdx + 1
	n := len(s)
	braceDepth := 0
	for i < n {
		ch := s[i]
		if ch == '\\' && braceDepth == 0 {
			i += 2
			continue
		}
		if interpolated {
			if ch == '{' {
				if i+1 < n && s[i+1] == '{' {
					i += 2
					continue
				}
				braceDepth++
				i++
				continue
			}
			if ch == '}' {
				if braceDepth == 0 && i+1 < n && s[i+1] == '}' {
					i += 2
					continue
				}
				if braceDepth > 0 {
					braceDepth--
					i++
					continue
				}
			}
			if braceDepth > 0 && ch == '"' {
				next, err := scanQuotedString(s, i, false)
				if err != nil {
					return 0, err
				}
				i = next
				continue
			}
		}
		if ch == '"' && braceDepth == 0 {
			return i + 1, nil
		}
		i++
	}
	return 0, fmt.Errorf("unterminated C# string at offset %d", quoteIdx)
}

func scanCharLiteral(s string, quoteIdx int) (int, error) {
	i := quoteIdx + 1
	n := len(s)
	if i < n && s[i] == '\\' {
		i += 2
	} else if i < n {
		i++
	}
	if i < n && s[i] == '\'' {
		return i + 1, nil
	}
	return 0, fmt.Errorf("unterminated C# char literal at offset %d", quoteIdx)
}

func writeEscapedExpr(out *bytes.Buffer, expr string, attrQuote byte) {
	for i := 0; i < len(expr); i++ {
		switch expr[i] {
		case '&':
			// Preserve already-escaped standard XML entities.
			if hasXMLEntity(expr[i:]) {
				out.WriteByte('&')
			} else {
				out.WriteString("&amp;")
			}
		case '<':
			out.WriteString("&lt;")
		case '>':
			out.WriteString("&gt;")
		case '"':
			if attrQuote == '"' {
				out.WriteString("&quot;")
			} else {
				out.WriteByte('"')
			}
		case '\'':
			if attrQuote == '\'' {
				out.WriteString("&apos;")
			} else {
				out.WriteByte('\'')
			}
		default:
			out.WriteByte(expr[i])
		}
	}
}

func hasXMLEntity(s string) bool {
	for _, ent := range []string{"&amp;", "&lt;", "&gt;", "&quot;", "&apos;"} {
		if strings.HasPrefix(s, ent) {
			return true
		}
	}
	return false
}
