package main

import "testing"

func TestPTRules(t *testing.T) {
	for _, test := range []struct{ title, want string }{{"進撃の巨人", "unknown"}, {"[簡體] 漫画", "zh-Hans"}, {"【繁體】漫畫", "zh-Hant"}, {"[日文] 漫画", "ja"}, {"[简体][日语] 漫画", "multi"}} {
		if got := ptLanguage(test.title); got != test.want {
			t.Errorf("%s: %s != %s", test.title, got, test.want)
		}
	}
	rules := ptRules{Include: []string{"巨人"}, Exclude: []string{"试看"}, Languages: []string{"zh-Hans"}, MinSize: 10, MaxSize: 100}
	if !validPTRules(&rules) {
		t.Fatal("valid rule rejected")
	}
	for _, test := range []struct {
		title string
		size  int64
		match bool
	}{{"[簡體] 巨人", 50, true}, {"[简体] 巨人試看", 50, false}, {"[日文] 巨人", 50, false}, {"[简体] 巨人", 5, false}, {"[简体] 巨人", 101, false}, {"巨人", 50, false}} {
		matched, _, _ := ptRuleDecision(rules, ptEntry{Title: test.title, Size: test.size})
		if matched != test.match {
			t.Errorf("rule mismatch: %s", test.title)
		}
	}
	rules.PreferredLanguage = "ja"
	if validPTRules(&rules) {
		t.Fatal("preferred language outside allowed range accepted")
	}
}
