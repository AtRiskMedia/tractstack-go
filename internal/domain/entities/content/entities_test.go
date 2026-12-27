package content

import (
	"encoding/json"
	"testing"
)

func TestTheLookOfAPageIsPrivate(t *testing.T) {
	page := &StoryFragmentNode{Meta: map[string]json.RawMessage{MetaKeyLook: json.RawMessage(`{}`), MetaKeyStriping: json.RawMessage(`{}`)}}
	if public := page.ForPublic(); len(public.Meta) != 1 || public.Meta[MetaKeyLook] != nil {
		t.Errorf("the public is sent %v", public.Meta)
	}
}
