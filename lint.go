package eclint

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"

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

// validateContext is where the validations rules are applied
func validateContext( //nolint:funlen,gocyclo
	ctx context.Context,
	r io.Reader,
	charset string,
	log logr.Logger,
	def *definition,
) <-chan error {
	errChan := make(chan error)

	go func() {
		defer close(errChan)

		var err error

		if err != nil {
			select {
			case errChan <- err:
				// nominal case
			case <-ctx.Done():
				log.V(2).Info(ctx.Err().Error())
				return
			}
		}

		err = ReadLinesContext(ctx, r, func(ctx context.Context, index int, data []byte) error {
			var err error

			// The last line may not have the expected ending.
			if def.LastLine != nil && def.EndOfLine != "" && def.EndOfLine != UnsetValue {
				err = endOfLine(def.EndOfLine, def.LastLine)
				// XXX not so nice hack
				if ve, ok := err.(ValidationError); ok {
					ve.Line = def.LastLine
					ve.Index = def.LastIndex

					def.LastLine = data
					def.LastIndex = index

					select {
					case errChan <- ve:
						// nominal case
					case <-ctx.Done():
						log.V(2).Info(ctx.Err().Error(), "index", def.LastIndex, "err", ctx.Err())
						return ctx.Err()
					}
				}
			}

			def.LastLine = data
			def.LastIndex = index

			if def.IndentStyle != "" && def.IndentStyle != UnsetValue && def.IndentSize > 0 {
				if def.InsideBlockComment && def.BlockCommentEnd != nil {
					def.InsideBlockComment = !isBlockCommentEnd(def.BlockCommentEnd, data)
				}

				err = indentStyle(def.IndentStyle, def.IndentSize, data)
				if err != nil && def.InsideBlockComment && def.BlockComment != nil {
					// The indentation may fail within a block comment.
					if ve, ok := err.(ValidationError); ok {
						err = checkBlockComment(ve.Position, def.BlockComment, data)
					}
				}

				if err == nil && !def.InsideBlockComment && def.BlockCommentStart != nil {
					def.InsideBlockComment = isBlockCommentStart(def.BlockCommentStart, data)
				}
			}

			if err == nil && def.TrimTrailingWhitespace != nil && *def.TrimTrailingWhitespace {
				err = trimTrailingWhitespace(data)
			}

			if err == nil && def.MaxLength > 0 {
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
				err = MaxLineLength(def.MaxLength, def.TabWidth, d)
			}

			// Enrich the error with the line number
			if ve, ok := err.(ValidationError); ok {
				ve.Line = data
				ve.Index = index

				select {
				case errChan <- ve:
					// nominal case
				case <-ctx.Done():
					log.V(2).Info(ctx.Err().Error(), "index", index)
					def.LastLine = nil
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
				log.V(2).Info(ctx.Err().Error())
				return
			}
		}

		err = validateLastLine(def)
		if err != nil {
			if ve, ok := err.(ValidationError); ok {
				ve.Line = def.LastLine
				ve.Index = def.LastIndex
				err = ve
			}

			select {
			case errChan <- err:
				// nominal case
			case <-ctx.Done():
				log.V(2).Info(ctx.Err().Error(), "index", def.LastIndex)
			}
		}
	}()

	return errChan
}

// validateLastLine
func validateLastLine(def *definition) error {
	if def.LastLine != nil && def.InsertFinalNewline != nil {
		var lastChar byte

		if len(def.LastLine) > 0 {
			lastChar = def.LastLine[len(def.LastLine)-1]
		}

		if lastChar != 0x0 && lastChar != cr && lastChar != lf {
			if *def.InsertFinalNewline {
				return fmt.Errorf("missing the final newline")
			}
		} else {
			if def.EndOfLine != "" {
				err := endOfLine(def.EndOfLine, def.LastLine)
				if err != nil && !*def.InsertFinalNewline {
					return fmt.Errorf("found an extraneous final newline")
				}
			}
		}
	}

	return nil
}

// validate is where the validations rules are applied
func validate(
	r io.Reader,
	charset string,
	log logr.Logger,
	def *definition,
) []error {
	errs := make([]error, 0)

	errChan := validateContext(context.Background(), r, charset, log, def)

	for err := range errChan {
		errs = append(errs, err)
	}

	return errs
}

// LintContext does lint but with a context
func LintContext(ctx context.Context, filename string, log logr.Logger) <-chan error { //nolint:funlen
	errChan := make(chan error)

	go func() {
		defer close(errChan)

		def, err := newDefinitionForFilename(filename)
		if err != nil {
			errChan <- err
			return
		}

		fp, err := os.Open(filename)
		if err != nil {
			errChan <- fmt.Errorf("cannot open %s. %w", filename, err)
			return
		}

		defer fp.Close()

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
			log.V(1).Info("skipped unreadable or empty file")
			return
		}

		charset, isBinary, err := ProbeCharsetOrBinary(r, def.Charset, log)
		if err != nil {
			errChan <- err
			return
		}

		if isBinary {
			log.V(1).Info("binary file detected and skipped")
			return
		}

		log.V(2).Info("charset probed", "charset", charset)

		eChan := validateContext(ctx, r, charset, log, def)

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
