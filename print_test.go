package eclint_test

import (
	"bytes"
	"errors"
	"testing"

	tlogr "github.com/go-logr/logr/testing"
	"github.com/logrusorgru/aurora"
	"gitlab.com/greut/eclint"
)

func TestPrintError(t *testing.T) {
	tests := []struct {
		Name      string
		HasOutput bool
		Error     error
	}{
		{
			Name:      "simple error",
			HasOutput: true,
			Error:     errors.New("random error"),
		}, {
			Name:      "validation error",
			HasOutput: true,
			Error:     eclint.ValidationError{},
		}, {
			Name:      "complete validation error",
			HasOutput: true,
			Error: eclint.ValidationError{
				Line:     []byte("Hello"),
				Index:    1,
				Position: 2,
			},
		},
	}

	l := tlogr.TestLogger{}
	au := aurora.NewAurora(false)

	for _, tc := range tests {
		tc := tc

		// Test the nominal case
		t.Run(tc.Name, func(t *testing.T) {
			t.Parallel()
			buf := bytes.NewBuffer(make([]byte, 0, 1024))
			opt := eclint.Option{
				Log:    l,
				Stdout: buf,
				Stderr: buf,
			}
			err := eclint.PrintError(opt, au, tc.Name, tc.Error)
			if err != nil {
				t.Error("no errors were expected")
			}
			outputLength := buf.Len()
			if (outputLength > 0) != tc.HasOutput {
				t.Errorf("unexpected output length got %d, wanted %v", outputLength, tc.HasOutput)
			}
		})
	}
}
