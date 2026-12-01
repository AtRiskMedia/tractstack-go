package transcript

// SpanType is one kind of typed span a moment can carry. The registry is
// shared by the transcript workspace and by page recipes, and is mirrored for
// display in the frontend's constants/spanTypes.ts.
type SpanType struct {
	// ID is the value stored on a span and listed by a recipe section.
	ID string
	// Label is the name shown to the user.
	Label string
	// Placeholder is the prompt placeholder name (used as {{Placeholder}})
	// that receives a moment's spans of this type.
	Placeholder string
}

// SpanTypes is the registry of span types. Add an entry to extend the set.
var SpanTypes = []SpanType{
	{ID: "headline", Label: "Headline", Placeholder: "HEADLINES"},
	{ID: "anecdote", Label: "Anecdote", Placeholder: "ANECDOTES"},
	{ID: "quote", Label: "Quote", Placeholder: "QUOTES"},
}

// FindSpanType returns the registered span type with the given id.
func FindSpanType(id string) (SpanType, bool) {
	for _, spanType := range SpanTypes {
		if spanType.ID == id {
			return spanType, true
		}
	}
	return SpanType{}, false
}

// IsSpanType reports whether id is a registered span type.
func IsSpanType(id string) bool {
	_, ok := FindSpanType(id)
	return ok
}
