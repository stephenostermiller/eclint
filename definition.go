package eclint

import (
	"fmt"
	"strconv"

	"github.com/editorconfig/editorconfig-core-go/v2"
)

// definition contains the fields that aren't native to EditorConfig.Definition
type definition struct {
	editorconfig.Definition
	BlockCommentStart []byte
	BlockComment      []byte
	BlockCommentEnd   []byte
	MaxLength         int
	TabWidth          int
}

func newDefinition(d *editorconfig.Definition) (*definition, error) {
	def := &definition{
		Definition: *d,
		TabWidth:   d.TabWidth,
	}

	if def.IndentStyle != "" && def.IndentStyle != UnsetValue {
		bs, ok := def.Raw["block_comment_start"]
		if ok && bs != "" && bs != UnsetValue {
			def.BlockCommentStart = []byte(bs)
			bc, ok := def.Raw["block_comment"]

			if ok && bc != "" && bs != UnsetValue {
				def.BlockComment = []byte(bc)
			}

			be, ok := def.Raw["block_comment_end"]
			if !ok || be == "" || be == UnsetValue {
				return nil, fmt.Errorf(".editorconfig: block_comment_end was expected, none were found")
			}

			def.BlockCommentEnd = []byte(be)
		}
	}

	if mll, ok := def.Raw["max_line_length"]; ok && mll != "off" && mll != UnsetValue {
		ml, er := strconv.Atoi(mll)
		if er != nil || ml < 0 {
			return nil, fmt.Errorf(".editorconfig: max_line_length expected a non-negative number, got %q", mll)
		}

		def.MaxLength = ml

		if def.TabWidth <= 0 {
			def.TabWidth = DefaultTabWidth
		}
	}

	return def, nil
}

func newDefinitionForFilename(filename string) (*definition, error) {
	// XXX editorconfig should be able to treat a flux of
	// filenames with caching capabilities.
	d, err := editorconfig.GetDefinitionForFilename(filename)
	if err != nil {
		return nil, fmt.Errorf("cannot get definition for filename %s. %w", filename, err)
	}

	return newDefinition(d)
}
