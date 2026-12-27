// Package content defines the content map
package content

// MapItem represents a single item in the content map, containing metadata and hierarchy information.
type MapItem struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Slug         string   `json:"slug"`
	Type         string   `json:"type"`
	Theme        *string  `json:"theme,omitempty"`
	CategorySlug *string  `json:"categorySlug,omitempty"`
	IsContext    *bool    `json:"isContext,omitempty"`
	ParentID     *string  `json:"parentId,omitempty"`
	ParentTitle  *string  `json:"parentTitle,omitempty"`
	ParentSlug   *string  `json:"parentSlug,omitempty"`
	Panes        []string `json:"panes,omitempty"`
	Description  *string  `json:"description,omitempty"`
	Topics       []string `json:"topics,omitempty"`
	Changed      *string  `json:"changed,omitempty"`
	// Created is a page's only: the day it was published, for an article brought from elsewhere.
	Created         *string `json:"created,omitempty"`
	SocialImagePath *string `json:"socialImagePath,omitempty"`
	ThumbSrc        *string `json:"thumbSrc,omitempty"`
	ThumbSrcSet     *string `json:"thumbSrcSet,omitempty"`
	Scale           *string `json:"scale,omitempty"`
	Promoted        *bool   `json:"promoted,omitempty"`
	// CodeHook is the ready-made block a pane shows, if it shows one.
	CodeHook *string `json:"codeHook,omitempty"`
	// IsPublished is false for a draft page. Only a signed-in admin or editor is sent it.
	IsPublished *bool `json:"isPublished,omitempty"`
}
