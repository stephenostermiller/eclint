package eclint

import (
	"bytes"
	"context"
	"fmt"
	"strconv"

	"github.com/logrusorgru/aurora"
)

// PrintErrorsContext is the rich output of the program.
//
// By calling the CancelFunc, it asks the upstream goroutine to stop producing
// errors in the channel as this ones won't be read.
func PrintErrorsContext(
	ctx context.Context,
	cancel context.CancelFunc,
	opt Option,
	filename string,
	errsChan <-chan error,
) (int, error) {
	defer cancel()

	counter := 0

	stdout := opt.Stdout

	au := aurora.NewAurora(opt.IsTerminal && !opt.NoColors)

outer:
	for {
		select {
		case <-ctx.Done():
			return counter, ctx.Err()
		case err, ok := <-errsChan:
			if !ok {
				break outer
			}

			if counter == 0 && !opt.Summary {
				fmt.Fprintf(stdout, "%s:\n", au.Magenta(filename))
			}

			e := PrintError(opt, au, filename, err)
			if e != nil {
				return counter, e
			}

			counter++

			if ok := !opt.Summary && printSkipping(opt, counter); ok {
				break outer
			}
		}
	}

	if counter > 0 && opt.Summary {
		fmt.Fprintf(stdout, "%s: %d\n", au.Magenta(filename), counter)
	}

	return counter, nil
}

// printSkipping checks if no more linting should be done.
func printSkipping(opt Option, counter int) bool {
	if opt.ShowFileErrorQuantity > 0 && counter >= opt.ShowFileErrorQuantity {
		fmt.Fprintln(
			opt.Stdout,
			fmt.Sprintf(" ... some errors were skipped."),
		)

		return true
	}

	return false
}

// PrintError prints one error.
func PrintError(opt Option, au aurora.Aurora, filename string, err error) error {
	log := opt.Log
	stdout := opt.Stdout
	stderr := opt.Stderr

	if ve, ok := err.(ValidationError); ok {
		log.V(3).Info("lint error", "error", ve)

		if !opt.Summary {
			vi := au.Green(strconv.Itoa(ve.Index + 1))
			vp := au.Green(strconv.Itoa(ve.Position + 1))
			fmt.Fprintf(stdout, "%s:%s: %s\n", vi, vp, ve.Message)

			l, err := errorAt(au, ve.Line, ve.Position)
			if err != nil {
				log.Error(err, "line formating failure", "error", ve)
				return err
			}

			fmt.Fprintln(stdout, l)
		}
	} else {
		log.V(2).Info("lint error", "filename", filename, "error", err.Error())
		if !opt.Summary {
			fmt.Fprintf(stderr, "%s %s\n", au.Red("[ERROR]"), err)
		} else {
			fmt.Fprintf(stderr, "%s: %s %s\n", au.Magenta(filename), au.Red("[ERROR]"), err)
		}
	}

	return nil
}

// errorAt highlights the ValidationError position within the line.
func errorAt(au aurora.Aurora, line []byte, position int) (string, error) {
	b := bytes.NewBuffer(make([]byte, len(line)))

	if position > len(line)-1 {
		position = len(line) - 1
	}

	for i := 0; i < position; i++ {
		if line[i] != cr && line[i] != lf {
			if err := b.WriteByte(line[i]); err != nil {
				return "", err
			}
		}
	}

	// Rewind the 0x10xxxxxx that are UTF-8 continuation markers
	for i := position; i > 0; i-- {
		if (line[i] >> 6) != 0b10 {
			break
		}
		position--
	}

	// XXX this will break every non latin1 line.
	s := " "
	if position < len(line)-1 {
		s = string(line[position : position+1])
	}

	if _, err := b.WriteString(au.White(s).BgRed().String()); err != nil {
		return "", err
	}

	for i := position + 1; i < len(line); i++ {
		if line[i] != cr && line[i] != lf {
			if err := b.WriteByte(line[i]); err != nil {
				return "", err
			}

			if (line[i] >> 6) == 0b10 {
				position++
			}
		}
	}

	return b.String(), nil
}
