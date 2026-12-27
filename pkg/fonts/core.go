// Package fonts holds the core font set, built into the program: pkg/ is not on every
// server the program runs on.
package fonts

import (
	"embed"
	"encoding/json"
	"fmt"
)

// Face is one font file of a family: a weight, for one range of characters.
type Face struct {
	File   string `json:"file"`
	Weight int    `json:"weight"`
	Range  string `json:"range,omitempty"`
	SHA256 string `json:"sha256"`
}

// Family is a typeface.
type Family struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Generic string `json:"generic"`
	Faces   []Face `json:"faces"`
}

// Pair is a heading family, in the weight it is meant to have, with a text family.
type Pair struct {
	ID            string `json:"id"`
	Heading       string `json:"heading"`
	HeadingWeight int    `json:"headingWeight"`
	Text          string `json:"text"`
}

// Core is the set every site can choose from.
type Core struct {
	Pairs    []Pair   `json:"pairs"`
	Families []Family `json:"families"`
}

//go:embed core.json
var manifest []byte

//go:embed core
var files embed.FS

// Set is the core set, as pkg/scripts/fetch-core-fonts.py wrote it.
var Set = func() Core {
	var core Core
	if err := json.Unmarshal(manifest, &core); err != nil {
		panic(fmt.Sprintf("pkg/fonts/core.json: %v", err))
	}
	return core
}()

var names = func() map[string]bool {
	named := map[string]bool{}
	for _, family := range Set.Families {
		for _, face := range family.Faces {
			named[face.File] = true
		}
	}
	return named
}()

// Read returns a font file of the set; ok is false for any other name.
func Read(file string) (data []byte, ok bool) {
	if !names[file] {
		return nil, false
	}
	data, err := files.ReadFile("core/" + file)
	return data, err == nil
}
