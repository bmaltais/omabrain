package layer

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// frontmatter is the YAML header of a SKILL.md, as loose values.
type frontmatter map[string]any

// str is a field as text, with runs of white space made one space; "" when
// the field is missing. A number or a boolean is written as YAML would.
func (f frontmatter) str(key string) string {
	v, ok := f[key]
	if !ok || v == nil {
		return ""
	}
	if _, isMap := v.(map[string]any); isMap {
		return ""
	}
	return strings.Join(strings.Fields(fmt.Sprint(v)), " ")
}

// bool is a field that is true: YAML true, or the text "true" in any case.
func (f frontmatter) bool(key string) bool {
	switch v := f[key].(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(strings.TrimSpace(v), "true")
	}
	return false
}

// strMap is a field that is a mapping, with its values as text (the
// specification says strings; a number such as version: 1.0 is kept as text).
func (f frontmatter) strMap(key string) map[string]string {
	m, ok := f[key].(map[string]any)
	if !ok || len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = fmt.Sprint(v)
	}
	return out
}

// parseFrontmatter reads the YAML between the "---" lines that open a
// SKILL.md. A value with an unquoted colon, which other harnesses accept and
// YAML does not, is retried with such values quoted.
func parseFrontmatter(data []byte) (frontmatter, error) {
	fm, _, err := parseFrontmatterBody(data)
	return fm, err
}

func parseFrontmatterBody(data []byte) (frontmatter, string, error) {
	text := strings.ReplaceAll(strings.TrimPrefix(string(data), "\xef\xbb\xbf"), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	if len(lines) == 0 || strings.TrimRight(lines[0], " \t") != "---" {
		return nil, "", errors.New("no frontmatter (the file must start with ---)")
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimRight(lines[i], " \t") == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		return nil, "", errors.New("the frontmatter has no closing ---")
	}
	block := strings.Join(lines[1:end], "\n")
	var raw map[string]any // not frontmatter: a nested mapping would take that type too
	err := yaml.Unmarshal([]byte(block), &raw)
	if err != nil {
		if err2 := yaml.Unmarshal([]byte(quoteColonValues(block)), &raw); err2 != nil {
			return nil, "", fmt.Errorf("the frontmatter is not valid YAML: %v", err)
		}
	}
	if raw == nil {
		return nil, "", errors.New("the frontmatter is empty")
	}
	return frontmatter(raw), strings.TrimSpace(strings.Join(lines[end+1:], "\n")), nil
}

var plainKeyValue = regexp.MustCompile(`^([A-Za-z0-9_-]+):[ \t]+(.+)$`)

// quoteColonValues wraps in single quotes each top-level "key: value" whose
// plain value holds ": " (the unquoted colon of the Agent Skills guide).
func quoteColonValues(block string) string {
	lines := strings.Split(block, "\n")
	for i, ln := range lines {
		m := plainKeyValue.FindStringSubmatch(ln)
		if m == nil {
			continue
		}
		v := strings.TrimSpace(m[2])
		if !strings.Contains(v, ": ") || strings.ContainsAny(v[:1], `'"|>[{&*!%@`+"`") {
			continue
		}
		lines[i] = m[1] + ": '" + strings.ReplaceAll(v, "'", "''") + "'"
	}
	return strings.Join(lines, "\n")
}
