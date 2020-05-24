package eclint

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/go-cmd/cmd"
	"github.com/go-logr/logr"
)

// ListFilesContext lists the files in an asynchronous fashion
//
// When its empty, it relies on `git ls-files` first, which
// whould fail if `git` is not present or the current working
// directory is not managed by it. In that case, it work the
// current working directory.
//
// When args are given, it recursively walks into them.
func ListFilesContext(ctx context.Context, log logr.Logger, args ...string) (<-chan string, <-chan error) {
	if len(args) > 0 {
		return WalkContext(ctx, args...)
	}

	return GitLsFilesContext(ctx, ".")
}

// WalkContext iterates on each path item recursively (asynchronously).
//
// Future work: use godirwalk.
func WalkContext(ctx context.Context, paths ...string) (<-chan string, <-chan error) {
	filesChan := make(chan string, 128)
	errChan := make(chan error, 1)

	go func() {
		defer close(filesChan)
		defer close(errChan)

		for _, path := range paths {
			err := filepath.Walk(path, func(filename string, _ os.FileInfo, e error) error {
				if e != nil {
					return e
				}

				select {
				case filesChan <- filename:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			})

			if err != nil {
				errChan <- err
				break
			}
		}
	}()

	return filesChan, errChan
}

// AsyncGitLsFiles returns the list of file base on what is in the git index (asynchronously).
//
// -z is mandatory as some repositories non-ASCII file names which creates
// quoted and escaped file names. This method also returns directories for
// any submodule there is. Submodule will be skipped afterwards and thus
// not checked.
func GitLsFilesContext(ctx context.Context, path string) (<-chan string, <-chan error) {
	filesChan := make(chan string, 128)
	errChan := make(chan error, 1)

	go func() {
		defer close(filesChan)
		defer close(errChan)

		emptyByte := byte(0)
		opts := cmd.Options{
			Streaming: true,
			SplitChar: &emptyByte,
		}
		cmd := cmd.NewCmdOptions(opts, "git", "ls-files", "-z", path)

		cmd.Start()

		stdOut := true
		stdErr := true
		for stdErr && stdOut {
			select {
			case <-ctx.Done():
				err := cmd.Stop()
				if err != nil {
					err = ctx.Err()
				}
				errChan <- err
			case line, ok := <-cmd.Stdout:
				if !ok {
					stdOut = false
					break
				}

				println(line)
				filesChan <- line
			case line, ok := <-cmd.Stderr:
				if !ok {
					stdOut = false
					break
				}

				errChan <- fmt.Errorf(line)
			}
		}
	}()

	return filesChan, errChan
}
