package services

import (
	"reflect"
	"testing"
)

func TestImpressionFromNode(t *testing.T) {
	full := func() map[string]any {
		return map[string]any{
			"id": "imp1", "nodeType": "Impression", "parentId": "stored-parent", "tagName": "impression",
			"title": "Title", "body": "Body", "buttonText": "Go", "actionsLisp": "(goto (home))",
		}
	}

	got, ok := impressionFromNode("pane1", full())
	want := map[string]any{
		"id": "imp1", "nodeType": "Impression", "tagName": "impression", "parentId": "pane1",
		"title": "Title", "body": "Body", "buttonText": "Go", "actionsLisp": "(goto (home))",
	}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("the saved shape: got %v %v, want %v", got, ok, want)
	}

	skipped := map[string]func(map[string]any){
		"the old stripped shape": func(n map[string]any) {
			for _, key := range []string{"tagName", "title", "body", "buttonText", "actionsLisp"} {
				delete(n, key)
			}
		},
		"title missing":         func(n map[string]any) { delete(n, "title") },
		"title nil":             func(n map[string]any) { n["title"] = nil },
		"body not a string":     func(n map[string]any) { n["body"] = 7 },
		"buttonText empty":      func(n map[string]any) { n["buttonText"] = "" },
		"actionsLisp missing":   func(n map[string]any) { delete(n, "actionsLisp") },
		"id missing":            func(n map[string]any) { delete(n, "id") },
		"another node type":     func(n map[string]any) { n["nodeType"] = "TagElement" },
		"another tag":           func(n map[string]any) { n["tagName"] = "p" },
		"an emptied impression": func(n map[string]any) { n["title"], n["body"], n["buttonText"], n["actionsLisp"] = "", "", "", "" },
	}
	for name, change := range skipped {
		node := full()
		change(node)
		if impression, ok := impressionFromNode("pane1", node); ok {
			t.Errorf("%s: want skipped, got %v", name, impression)
		}
	}
}
