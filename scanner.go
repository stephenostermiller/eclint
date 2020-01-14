package eclint

import (
	"bufio"
	"context"
	"io"
)

// LineContextFunc is the callback for a line with a context.
//
// It returns the line number starting from zero.
type LineContextFunc func(context.Context, int, []byte) error

// SplitLines works like bufio.ScanLines while keeping the line endings.
func SplitLines(data []byte, atEOF bool) (int, []byte, error) {
	i := 0
	for i < len(data) {
		if data[i] == cr {
			i++

			if i < len(data) && data[i] == lf {
				i++
			}

			return i, data[0:i], nil
		} else if data[i] == lf {
			i++
			return i, data[0:i], nil
		}
		i++
	}

	if !atEOF {
		return 0, nil, nil
	}

	if atEOF && i != 0 {
		return 0, data, bufio.ErrFinalToken
	}

	return 0, nil, io.EOF
}

// ReadLinesContext consumes the reader and emit each line via the LineFunc
//
// Line numbering starts at 0. Scanner is pretty smart an will reuse
// its memory structure. This is somehing we explicitly avoid by copying
// the content to a new slice.
func ReadLinesContext(ctx context.Context, r io.Reader, fn LineContextFunc) error {
	sc := bufio.NewScanner(r)
	sc.Split(SplitLines)

	i := 0

	for sc.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		// We must copy the line otherwise, it gets
		// reused pretty quickly.
		l := sc.Bytes()
		line := make([]byte, len(l))

		copy(line, l)

		err := fn(ctx, i, line)
		if err != nil {
			return err
		}

		i++
	}

	return nil
}
