package repositories

import (
	"fmt"
	"strings"
)

// UsageRef names one item that still uses another.
type UsageRef struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// InUseError is returned by a delete that was refused because other content still uses
// the item. Handlers answer it with 409 and the list.
type InUseError struct {
	Kind   string
	ID     string
	UsedBy []UsageRef
}

func (e *InUseError) Error() string {
	return e.Kind + " is in use"
}

// MissingReferenceError is returned by a write that names items which do not exist.
// Handlers answer it with 400.
type MissingReferenceError struct {
	Kind string
	IDs  []string
}

func (e *MissingReferenceError) Error() string {
	return fmt.Sprintf("unknown %s id: %s", e.Kind, strings.Join(e.IDs, ", "))
}
