package eclint

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/editorconfig/editorconfig-core-go/v2"
	"github.com/go-logr/logr"
)

// DefaultTabWidth sets the width of a tab used when counting the line length
const DefaultTabWidth = 8

const (
	// UnsetValue is the value equivalent to an empty / unset one.
	UnsetValue = "unset"
	// TabValue is the value representing tab indentation (the ugly one)
	TabValue = "tab"
	// SpaceValue is the value representing space indentation (the good one)
	SpaceValue = "space"
	// Utf8 is the ubiquitous character set
	Utf8 = "utf-8"
)

// extraDefinition contains the fields that aren't native to EditorConfig.
type extraDefinition struct {
	BlockCommentStart []byte
	BlockComment      []byte
	BlockCommentEnd   []byte
	MaxLength         int
	TabWidth          int
}

// validateContext is where the validations rules are applied
func validateContext( //nolint:funlen,gocyclo
	ctx context.Context,
	r io.Reader,
	charset string,
	log logr.Logger,
	def *editorconfig.Definition,
	extraDef *extraDefinition,
) <-chan error {
	errChan := make(chan error)

	go func() {
		defer close(errChan)

		indentSize, _ := strconv.Atoi(def.IndentSize)

		var lastLine []byte

		var lastIndex int

		var insideBlockComment bool

		var err error

		if err != nil {
			select {
			case errChan <- err:
				// nominal case
			case <-ctx.Done():
				log.V(2).Info("context is gone")
				return
			}
		}

		err = ReadLinesContext(ctx, r, func(ctx context.Context, index int, data []byte) error {
			var err error

			// The last line may not have the expected ending.
			if lastLine != nil && def.EndOfLine != "" && def.EndOfLine != UnsetValue {
				err = endOfLine(def.EndOfLine, lastLine)
				// XXX not so nice hack
				if ve, ok := err.(ValidationError); ok {
					ve.Line = lastLine
					ve.Index = lastIndex

					lastLine = data
					lastIndex = index

					select {
					case errChan <- ve:
						// nominal case
					case <-ctx.Done():
						log.V(2).Info("context is gone", "index", lastIndex, "err", ctx.Err())
						return ctx.Err()
					}
				}
			}

			lastLine = data
			lastIndex = index

			if def.IndentStyle != "" && def.IndentStyle != UnsetValue && def.IndentSize != UnsetValue {
				if insideBlockComment && extraDef.BlockCommentEnd != nil {
					insideBlockComment = !isBlockCommentEnd(extraDef.BlockCommentEnd, data)
				}

				err = indentStyle(def.IndentStyle, indentSize, data)
				if err != nil && insideBlockComment && extraDef.BlockComment != nil {
					// The indentation may fail within a block comment.
					if ve, ok := err.(ValidationError); ok {
						err = checkBlockComment(ve.Position, extraDef.BlockComment, data)
					}
				}

				if err == nil && !insideBlockComment && extraDef.BlockCommentStart != nil {
					insideBlockComment = isBlockCommentStart(extraDef.BlockCommentStart, data)
				}
			}

			if err == nil && def.TrimTrailingWhitespace != nil && *def.TrimTrailingWhitespace {
				err = trimTrailingWhitespace(data)
			}

			if err == nil && extraDef.MaxLength > 0 {
				// Remove any BOM from the first line.
				d := data
				if index == 0 && charset != "" {
					for _, bom := range [][]byte{utf8Bom} {
						if bytes.HasPrefix(data, bom) {
							d = data[len(utf8Bom):]
							break
						}
					}
				}
				err = MaxLineLength(extraDef.MaxLength, extraDef.TabWidth, d)
			}

			// Enrich the error with the line number
			if ve, ok := err.(ValidationError); ok {
				ve.Line = data
				ve.Index = index

				select {
				case errChan <- ve:
					// nominal case
				case <-ctx.Done():
					log.V(2).Info("context is gone", "index", index, "err", ctx.Err())
					lastLine = nil
					return ctx.Err()
				}

				return nil
			}

			return err
		})

		if err != nil {
			select {
			case errChan <- err:
				// nominal case
			case <-ctx.Done():
				log.V(2).Info("context is gone", "err", ctx.Err())
				return
			}
		}

		if lastLine != nil && def.InsertFinalNewline != nil {
			var err error

			var lastChar byte

			if len(lastLine) > 0 {
				lastChar = lastLine[len(lastLine)-1]
			}

			if lastChar != 0x0 && lastChar != cr && lastChar != lf {
				if *def.InsertFinalNewline {
					err = fmt.Errorf("missing the final newline")
				}
			} else {
				if def.EndOfLine != "" {
					err = endOfLine(def.EndOfLine, lastLine)
				}

				if err != nil {
					if !*def.InsertFinalNewline {
						err = fmt.Errorf("found an extraneous final newline")
					} else {
						err = nil
					}
				}
			}

			if err != nil {
				if ve, ok := err.(ValidationError); ok {
					ve.Line = lastLine
					ve.Index = lastIndex
					err = ve
				}

				select {
				case errChan <- err:
					// nominal case
				case <-ctx.Done():
					log.V(2).Info("context is gone", "index", lastIndex)
				}
			}
		}
	}()

	return errChan
}

// validate is where the validations rules are applied
func validate(
	r io.Reader,
	charset string,
	log logr.Logger,
	def *editorconfig.Definition,
	extraDef *extraDefinition,
) []error {
	errs := make([]error, 0)

	errChan := validateContext(context.Background(), r, charset, log, def, extraDef)

	for err := range errChan {
		errs = append(errs, err)
	}

	return errs
}

func overrideUsingPrefix(def *editorconfig.Definition, prefix string) error {
	for k, v := range def.Raw {
		if strings.HasPrefix(k, prefix) {
			nk := k[len(prefix):]
			def.Raw[nk] = v

			switch nk {
			case "indent_style":
				def.IndentStyle = v
			case "indent_size":
				def.IndentSize = v
			case "charset":
				def.Charset = v
			case "end_of_line":
				def.EndOfLine = v
			case "tab_width":
				i, err := strconv.Atoi(v)
				if err != nil {
					return fmt.Errorf("tab_width cannot be set. %w", err)
				}

				def.TabWidth = i
			case "trim_trailing_whitespace":
				return fmt.Errorf("%v cannot be overridden yet, pr welcome", nk)
			case "insert_final_newline":
				return fmt.Errorf("%v cannot be overridden yet, pr welcome", nk)
			}
		}
	}

	return nil
}

// LintContext does lint but with a context
func LintContext(ctx context.Context, filename string, log logr.Logger) <-chan error { // nolint:funlen,gocyclo
	errChan := make(chan error)

	log.V(1).Info("lint", "filename", filename)

	go func() {
		defer close(errChan)

		// XXX editorconfig should be able to treat a flux of
		// filenames with caching capabilities.
		def, err := editorconfig.GetDefinitionForFilename(filename)
		if err != nil {
			errChan <- fmt.Errorf("cannot get definition for filename %s. %w", filename, err)
			return
		}

		extraDef := &extraDefinition{
			TabWidth: def.TabWidth,
		}

		if def.IndentStyle != "" && def.IndentStyle != UnsetValue {
			bs, ok := def.Raw["block_comment_start"]
			if ok && bs != "" && bs != UnsetValue {
				extraDef.BlockCommentStart = []byte(bs)
				bc, ok := def.Raw["block_comment"]

				if ok && bc != "" && bs != UnsetValue {
					extraDef.BlockComment = []byte(bc)
				}

				be, ok := def.Raw["block_comment_end"]
				if !ok || be == "" || be == UnsetValue {
					errChan <- fmt.Errorf(".editorconfig: block_comment_end was expected, none were found")
					return
				}

				extraDef.BlockCommentEnd = []byte(be)
			}
		}

		if mll, ok := def.Raw["max_line_length"]; ok && mll != "off" && mll != UnsetValue {
			ml, er := strconv.Atoi(mll)
			if er != nil || ml < 0 {
				errChan <- fmt.Errorf(".editorconfig: max_line_length expected a non-negative number, got %q", mll)
				return
			}

			extraDef.MaxLength = ml

			if extraDef.TabWidth <= 0 {
				extraDef.TabWidth = DefaultTabWidth
			}
		}

		fp, err := os.Open(filename)
		if err != nil {
			errChan <- fmt.Errorf("cannot open %s. %w", filename, err)
			return
		}

		defer fp.Close()

		err = overrideUsingPrefix(def, "eclint_")
		if err != nil {
			errChan <- err
			return
		}

		r := bufio.NewReader(fp)

		ok, err := probeReadable(fp, r)
		if err != nil {
			errChan <- fmt.Errorf("cannot read %s. %w", filename, err)
			return
		}

		if !ok {
			log.V(2).Info("skipped unreadable or empty file", "filename", filename)
			return
		}

		charset, isBinary, err := ProbeCharsetOrBinary(r, def.Charset, log)
		if err != nil {
			errChan <- err
			return
		}

		if isBinary {
			log.V(2).Info("binary file detected and skipped", "filename", filename)
			return
		}

		log.V(2).Info("charset probed", "filename", filename, "charset", charset)

		eChan := validateContext(ctx, r, charset, log, def, extraDef)

		for {
			select {
			case <-ctx.Done():
				return
			case err, ok := <-eChan:
				if !ok {
					return
				}
				errChan <- err
			}
		}
	}()

	return errChan
}

// Lint does the hard work of validating the given file.
func Lint(filename string, log logr.Logger) []error {
	errs := make([]error, 0)

	errChan := LintContext(context.Background(), filename, log)

	for err := range errChan {
		errs = append(errs, err)
	}

	return errs
}
