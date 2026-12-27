package api

import "testing"

func TestEveryProblemHasPlainWords(t *testing.T) {
	for rule := range ruleLabels {
		if _, ok := clientWords[rule]; !ok && rule != "requirement_not_checked" { // that one is not on the list
			t.Errorf("no words for a client: %s", rule)
		}
	}
	for rule, w := range clientWords {
		if ruleLabels[rule] == "" || w[0] == "" || w[1] == "" {
			t.Errorf("%s: %q", rule, w)
		}
	}
}
