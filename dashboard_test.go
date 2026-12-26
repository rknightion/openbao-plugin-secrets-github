package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"unicode"

	"gotest.tools/v3/assert"
)

type grafanaDashboard struct {
	Panels []grafanaPanel `json:"panels"`
}

type grafanaPanel struct {
	ID      int              `json:"id"`
	Title   string           `json:"title"`
	Type    string           `json:"type"`
	Options grafanaPanelOpts `json:"options"`
	Targets []grafanaTarget  `json:"targets"`
}

type grafanaPanelOpts struct {
	TextMode string `json:"textMode"`
}

type grafanaTarget struct {
	Expr    string `json:"expr"`
	Instant bool   `json:"instant"`
}

func TestDashboardTokenCountPanelsAggregateAllLabels(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile("dashboard.json")
	assert.NilError(t, err)

	var dash grafanaDashboard
	err = json.Unmarshal(raw, &dash)
	assert.NilError(t, err)

	byTitle := make(map[string]grafanaPanel, len(dash.Panels))
	var unlabelledStatPanels []grafanaPanel
	for _, p := range dash.Panels {
		byTitle[p.Title] = p
		if p.Type == "stat" && p.Options.TextMode == "value" {
			unlabelledStatPanels = append(unlabelledStatPanels, p)
		}
	}

	requiredPanels := []string{
		"Token Creation Successes Over Period",
		"Token Creation Failures Over Period",
	}
	for _, title := range requiredPanels {
		t.Run("RequiredPanel/"+title, func(t *testing.T) {
			t.Parallel()

			p, ok := byTitle[title]
			assert.Assert(t, ok, "dashboard.json must contain panel %q", title)
			assert.Equal(t, p.Type, "stat")
			assert.Equal(t, p.Options.TextMode, "value")
			assert.Assert(t, len(p.Targets) > 0, "panel %q must define at least one target", title)
		})
	}

	assert.Assert(t, len(unlabelledStatPanels) >= len(requiredPanels))

	for _, p := range unlabelledStatPanels {
		t.Run(fmt.Sprintf("AggregatesAllLabels/id-%d/%s", p.ID, p.Title), func(t *testing.T) {
			t.Parallel()

			assert.Assert(t, len(p.Targets) > 0, "panel %q must define at least one target", p.Title)
			for i, target := range p.Targets {
				assert.Assert(t, target.Instant, "panel %q target %d must use instant query", p.Title, i)
				err := validateTotalSumExpr(target.Expr)
				assert.NilError(t, err, "panel %q (id=%d) query %q splits into multiple unlabelled values", p.Title, p.ID, target.Expr)
			}
		})
	}
}

func validateTotalSumExpr(expr string) error {
	s := strings.TrimSpace(expr)
	if s == "" {
		return fmt.Errorf("empty PromQL expression")
	}

	s = stripTrailingComparison(s)

	for {
		s = strings.TrimSpace(s)
		if inner, ok := stripOuterParens(s); ok {
			s = inner
			continue
		}
		if inner, ok := unwrapElementwiseFunc(s); ok {
			s = inner
			continue
		}
		break
	}

	if !hasKeywordPrefix(s, "sum") {
		return fmt.Errorf("expected ungrouped sum(...) aggregation to collapse all labels, got %q", s)
	}
	rest := strings.TrimSpace(s[len("sum"):])

	var modifiers [][2]string
	if mod, labels, after, ok, err := consumeGroupingModifier(rest); err != nil {
		return err
	} else if ok {
		modifiers = append(modifiers, [2]string{mod, labels})
		rest = strings.TrimSpace(after)
	}

	inner, after, ok := consumeBalancedGroup(rest, '(', ')')
	if !ok {
		return fmt.Errorf("expected sum(...) argument list in %q", s)
	}
	if strings.TrimSpace(inner) == "" {
		return fmt.Errorf("empty sum(...) argument in %q", s)
	}
	rest = strings.TrimSpace(after)

	if mod, labels, tail, ok, err := consumeGroupingModifier(rest); err != nil {
		return err
	} else if ok {
		modifiers = append(modifiers, [2]string{mod, labels})
		rest = strings.TrimSpace(tail)
	}

	if rest != "" {
		return fmt.Errorf("unexpected trailing PromQL tokens %q in %q", rest, s)
	}

	for _, m := range modifiers {
		mod, labels := m[0], strings.TrimSpace(m[1])
		switch mod {
		case "without":
			return fmt.Errorf("uses \"without (%s)\", leaving unlisted metric and scrape-target labels unaggregated", labels)
		case "by":
			if labels != "" {
				return fmt.Errorf("uses \"by (%s)\", leaving those labels unaggregated", labels)
			}
		}
	}

	return nil
}

func stripTrailingComparison(s string) string {
	var paren, bracket, brace int
	var quote byte
	escaped := false

	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' && quote != '`' {
				escaped = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}

		switch c {
		case '"', '\'', '`':
			quote = c
		case '(':
			paren++
		case ')':
			if paren > 0 {
				paren--
			}
		case '[':
			bracket++
		case ']':
			if bracket > 0 {
				bracket--
			}
		case '{':
			brace++
		case '}':
			if brace > 0 {
				brace--
			}
		case '>', '<', '=', '!':
			if paren == 0 && bracket == 0 && brace == 0 {
				for _, op := range []string{">=", "<=", "==", "!=", ">", "<"} {
					if strings.HasPrefix(s[i:], op) {
						return strings.TrimSpace(s[:i])
					}
				}
			}
		}
	}

	return s
}

func stripOuterParens(s string) (string, bool) {
	if !strings.HasPrefix(s, "(") {
		return "", false
	}
	inner, rest, ok := consumeBalancedGroup(s, '(', ')')
	if !ok || strings.TrimSpace(rest) != "" {
		return "", false
	}
	return inner, true
}

func unwrapElementwiseFunc(s string) (string, bool) {
	for _, fn := range []string{"round", "abs", "ceil", "floor", "clamp_min", "clamp_max"} {
		if !hasKeywordPrefix(s, fn) {
			continue
		}
		rest := strings.TrimSpace(s[len(fn):])
		inner, tail, ok := consumeBalancedGroup(rest, '(', ')')
		if !ok || strings.TrimSpace(tail) != "" {
			continue
		}
		firstArg := splitFirstTopLevelArg(inner)
		if firstArg != "" {
			return firstArg, true
		}
	}
	return "", false
}

func splitFirstTopLevelArg(s string) string {
	var paren, bracket, brace int
	var quote byte
	escaped := false

	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' && quote != '`' {
				escaped = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}

		switch c {
		case '"', '\'', '`':
			quote = c
		case '(':
			paren++
		case ')':
			if paren > 0 {
				paren--
			}
		case '[':
			bracket++
		case ']':
			if bracket > 0 {
				bracket--
			}
		case '{':
			brace++
		case '}':
			if brace > 0 {
				brace--
			}
		case ',':
			if paren == 0 && bracket == 0 && brace == 0 {
				return strings.TrimSpace(s[:i])
			}
		}
	}

	return strings.TrimSpace(s)
}

func hasKeywordPrefix(s, kw string) bool {
	if len(s) < len(kw) || !strings.EqualFold(s[:len(kw)], kw) {
		return false
	}
	if len(s) == len(kw) {
		return true
	}
	next := rune(s[len(kw)])
	return !unicode.IsLetter(next) && !unicode.IsDigit(next) && next != '_'
}

func consumeGroupingModifier(s string) (string, string, string, bool, error) {
	for _, kw := range []string{"by", "without"} {
		if !hasKeywordPrefix(s, kw) {
			continue
		}
		rest := strings.TrimSpace(s[len(kw):])
		labels, after, ok := consumeBalancedGroup(rest, '(', ')')
		if !ok {
			return "", "", "", false, fmt.Errorf("malformed %s(...) clause in %q", kw, s)
		}
		return kw, labels, after, true, nil
	}
	return "", "", s, false, nil
}

func consumeBalancedGroup(s string, openChar, closeChar byte) (string, string, bool) {
	if len(s) == 0 || s[0] != openChar {
		return "", "", false
	}

	depth := 0
	var quote byte
	escaped := false

	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' && quote != '`' {
				escaped = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}

		switch c {
		case '"', '\'', '`':
			quote = c
		case openChar:
			depth++
		case closeChar:
			depth--
			if depth == 0 {
				return s[1:i], s[i+1:], true
			}
		}
	}

	return "", "", false
}
