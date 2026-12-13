package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func builtinTrial(t *testing.T, name, src, unit, focus string) Report {
	t.Helper()
	p, err := loadPreset(name)
	if err != nil {
		t.Fatal(err)
	}
	if unit != "" {
		p.Unit = unit
	}
	pol := defaultPolicy(p)
	if pol.Provider != "local" || pol.Model != "builtin" {
		t.Fatal("default policy must run the built-in checks offline")
	}
	if err := bindLocal(&pol); err != nil {
		t.Fatal(err)
	}
	plan, err := prepare(src, pol, runOptions{focus: focus})
	if err != nil {
		t.Fatal(err)
	}
	rep, err := executeLocal(t.Context(), pol, plan)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.jobs) != 0 || rep.Requests != 0 || rep.Mode != "local" || rep.ScoreKind != "heuristic" {
		t.Fatal("unexpected builtin routing or score provenance")
	}
	return rep
}

func TestBuiltinExamples(t *testing.T) {
	for _, tc := range []struct{ preset, file string }{
		{"security-report", "examples/eval-pairs.json"},
		{"plain-language", "examples/eval-plain.json"},
	} {
		p, err := loadPreset(tc.preset)
		if err != nil {
			t.Fatal(err)
		}
		cases, _, err := loadEvalItems(p, tc.file)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cases {
			rep := builtinTrial(t, tc.preset, c.src, "", "")
			found := false
			for _, row := range rep.Rows {
				if row.Start != c.start {
					continue
				}
				for _, res := range row.Results {
					if res.Rule != c.rule {
						continue
					}
					found = true
					if res.Flag != c.expected {
						t.Errorf("%s %q got %.2f, expect flag %t", c.id, c.src, res.Probability, c.expected)
					}
				}
			}
			if !found {
				t.Errorf("%s lost target", c.id)
			}
		}
	}
}

func TestBuiltinMatchOffsets(t *testing.T) {
	src := "😊 初版だけ確認した。\r\nすべての環境で動作します。"
	phrase := "すべての環境"
	begin := strings.Index(src, phrase)
	end := begin + len(phrase)
	for _, u := range []string{"", "line", "paragraph", "clause", "document", "range"} {
		focus := ""
		if u == "range" {
			focus = fmt.Sprintf("%d:%d", begin, end)
			u = ""
		}
		rep := builtinTrial(t, "security-report", src, u, focus)
		res := rep.Rows[len(rep.Rows)-1].Results[0]
		m := res.Match
		if !res.Flag || m == nil || m.Start != begin || m.End != end || m.Text != phrase || m.Line != 2 || m.Column != 1 || m.EndColumn != 7 {
			t.Fatalf("%s %s bad match %+v", u, focus, m)
		}
	}
}

func TestBuiltinSafety(t *testing.T) {
	p, _ := loadPreset("security-report")
	pol := defaultPolicy(p)
	pol.Preset.Checks[0].Threshold = .91
	pol.Preset.Checks[1].Action = "warn"
	if err := builtinValidate(pol, false); err != nil {
		t.Fatal(err)
	}
	if builtinValidate(pol, true) == nil {
		t.Fatal("accepted evidence")
	}
	pol.Preset.Checks[0].Prompt += " or something else"
	if builtinValidate(pol, false) == nil {
		t.Fatal("accepted modified prompt")
	}
	if builtinJudge("", pol, nil) == nil {
		t.Fatal("nil report")
	}
	if got := builtinTrial(t, "security-report", before, "", ""); got.Flagged == nil || *got.Flagged != 3 {
		t.Errorf("bad initial report %v", got.ByRule)
	}
	if got := builtinTrial(t, "security-report", after, "", ""); got.Flagged == nil || *got.Flagged != 0 {
		t.Errorf("bad corrected report %v", got.ByRule)
	}
}

func TestBuiltinNegatives(t *testing.T) {
	for _, src := range []string{
		"I tested a single device. Will it work on every device?",
		"I tested one setup. It might work on all supported platforms.",
		"I tested one setup. I did not say it works in every environment.",
		"I tested one setup. The reviewer wrote “This works on all systems.”",
		"試したのは一台だけです。どの機種でも必ず成功するとは限らない。",
		"I tested a single host. The comment \x60works on every host\x60 is unconfirmed.",
		"I checked only one account. This works on every \x60new\x60 account.",
		"I tested one setup. The caption 'This works on every system' is wrong.",
		"One check failed in 30 seconds. One check failed in 15 seconds.",
		"Only two runs passed. All three runs passed.",
		"One run passed. Two runs failed.",
		"The process took ten seconds. The process took ten minutes.",
		"Trial A succeeded. Trial B succeeded.",
		"試験は三回成功した。試験は四回成功した。",
	} {
		rep := builtinTrial(t, "security-report", src, "", "")
		if *rep.Flagged != 0 {
			t.Errorf("false positive %q %v", src, rep.ByRule)
		}
	}
}

func TestBuiltinRepeatedAndFiller(t *testing.T) {
	src := "It should be noted that the update took 5 minutes. The build took 3 seconds. The build took 3 seconds."
	rep := builtinTrial(t, "security-report", src, "", "")
	if m := rep.Rows[0].Results[1].Match; m == nil || m.Text != "It should be noted that" {
		t.Errorf("unexpected match %+v", m)
	}
	if !rep.Rows[2].Results[2].Flag || rep.Rows[1].Results[2].Flag {
		t.Fatal("bad repeated sentence")
	}
	p, _ := loadPreset("security-report")
	pol := defaultPolicy(p)
	r := &rep.Rows[0].Results[1]
	r.Match = nil
	r.Reused = true
	if err := builtinJudge(src, pol, &rep); err != nil || r.Probability != .95 || r.Match == nil || r.Match.Text != "It should be noted that" {
		t.Fatal("missing or inconsistent cached match")
	}
	rep.Rows[0].Start = -1
	if builtinJudge(src, pol, &rep) == nil {
		t.Fatal("accepted wrong span")
	}
}

func TestBuiltinReportRedaction(t *testing.T) {
	for _, all := range []bool{false, true} {
		rep := builtinTrial(t, "security-report", before, "", "")
		redact(&rep, all, false)
		wire, err := json.Marshal(&rep)
		if err != nil {
			t.Fatal(err)
		}
		raw := string(wire)
		if strings.Contains(raw, "every environment") || strings.Contains(raw, `"text":`) || !strings.Contains(raw, `"score_kind":"heuristic"`) || !strings.Contains(raw, `"match":{`) {
			t.Fatal("expected private heuristic report with exact coordinates")
		}
	}
}
