package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"runtime"
	"runtime/pprof"
	"syscall"

	"golang.org/x/crypto/ssh/terminal"

	"github.com/editorconfig/editorconfig-core-go/v2"
	"github.com/mattn/go-colorable"
	"gitlab.com/greut/eclint"
	"k8s.io/klog/v2"
	"k8s.io/klog/v2/klogr"
)

var (
	version = "dev"
)

type fileResult struct {
	Filename string
	ErrChan  <-chan error
}

func main() { //nolint:funlen
	flagVersion := false
	forceColors := false
	cpuprofile := ""
	memprofile := ""
	log := klogr.New()
	opt := eclint.Option{
		Stdout:                os.Stdout,
		Stderr:                os.Stderr,
		ShowFileErrorQuantity: 10,
		ShowErrorQuantity:     100,
		IsTerminal:            terminal.IsTerminal(int(syscall.Stdout)), //nolint: unconvert
		Log:                   log,
	}

	if runtime.GOOS == "windows" {
		opt.Stdout = colorable.NewColorableStdout()
		opt.Stderr = colorable.NewColorableStderr()
	}

	// Flags
	klog.InitFlags(nil)
	flag.BoolVar(&flagVersion, "version", false, "print the version number")
	flag.BoolVar(&opt.NoColors, "no_colors", false, "disable color support detection")
	flag.BoolVar(&forceColors, "force_colors", false, "force colors")
	flag.BoolVar(&opt.Summary, "summary", false, "enable the summary view")
	flag.BoolVar(
		&opt.ShowAllErrors,
		"show_all_errors",
		false,
		fmt.Sprintf(
			"display all errors for each file (otherwise %d per file, and %d total are kept)",
			opt.ShowFileErrorQuantity,
			opt.ShowErrorQuantity,
		),
	)
	flag.IntVar(
		&opt.ShowFileErrorQuantity,
		"show_file_error_quantity",
		opt.ShowFileErrorQuantity,
		"display only the first n errors of each file (0 means all)",
	)
	flag.IntVar(
		&opt.ShowErrorQuantity,
		"show_error_quantity",
		opt.ShowErrorQuantity,
		"display only the first n errors (0 means all)",
	)
	flag.StringVar(&opt.Exclude, "exclude", "", "paths to exclude")
	flag.StringVar(&cpuprofile, "cpuprofile", "", "write cpu profile to `file`")
	flag.StringVar(&memprofile, "memprofile", "", "write mem profile to `file`")
	flag.Parse()

	if flagVersion {
		fmt.Fprintf(opt.Stdout, "eclint %s\n", version)
		return
	}

	if forceColors {
		opt.NoColors = false
		opt.IsTerminal = true
	}

	if cpuprofile != "" {
		f, err := os.Create(cpuprofile)
		if err != nil {
			log.Error(err, "could not create CPU profile", "cpuprofile", cpuprofile)
			os.Exit(1)

			return
		}
		defer f.Close()

		if err := pprof.StartCPUProfile(f); err != nil {
			log.Error(err, "could not start CPU profile")
		}
	}

	if opt.Summary {
		opt.ShowAllErrors = true
	}

	if opt.ShowAllErrors {
		opt.ShowFileErrorQuantity = 0
		opt.ShowErrorQuantity = 0
	}

	if opt.Exclude != "" {
		_, err := editorconfig.FnmatchCase(opt.Exclude, "dummy")
		if err != nil {
			log.Error(err, "error while handling the arguments")
			flag.Usage()

			return
		}
	}

	args := flag.Args()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	filesChan, errChan := eclint.ListFilesContext(ctx, log, args...)

	filesErrorsChan := lint(ctx, opt, filesChan, errChan)

	c := 0

outer:
	for {
		select {
		case result, ok := <-filesErrorsChan:
			if !ok {
				break outer
			}

			cx, cancel := context.WithCancel(context.TODO())

			total, err := eclint.PrintErrorsContext(cx, cancel, opt, result.Filename, result.ErrChan)
			if err != nil {
				log.Error(err, "print errors failure", "filename", result.Filename)
			}

			c += total
			if opt.ShowErrorQuantity > 0 && c >= opt.ShowErrorQuantity {
				opt.Log.V(1).Info("maximum error quantity has been reached, stopping")
				break outer
			}
		case <-ctx.Done():
			opt.Log.Error(ctx.Err(), "context is gone")
			break outer
		}
	}

	if memprofile != "" {
		f, err := os.Create(memprofile)
		if err != nil {
			log.Error(err, "could not create memory profile", "memprofile", memprofile)
		}
		defer f.Close()

		runtime.GC() // get up-to-date statistics

		if err := pprof.WriteHeapProfile(f); err != nil {
			log.Error(err, "could not write memory profile")
		}
	}

	if cpuprofile != "" {
		pprof.StopCPUProfile()
	}

	if c > 0 {
		opt.Log.V(1).Info("Some errors were found.", "count", c)
		os.Exit(1)
	}
}

func lint(ctx context.Context, opt eclint.Option, filesChan <-chan string, errChan <-chan error) <-chan *fileResult {
	filesErrorsChan := make(chan *fileResult, runtime.GOMAXPROCS(0))
	log := opt.Log

	go func() {
		defer close(filesErrorsChan)

	outer:
		for {
		inner:
			select {
			case filename, ok := <-filesChan:
				if !ok {
					break outer
				}

				// Skip excluded files
				if opt.Exclude != "" {
					ok, err := editorconfig.FnmatchCase(opt.Exclude, filename)
					if err != nil {
						log.Error(err, "exclude pattern failure", "exclude", opt.Exclude)

						break outer
					}

					if ok {
						log.V(2).Info("exclude", "filename", filename)
						break inner
					}
				}

				l := log.WithName("lint").WithValues("filename", filename)
				fr := &fileResult{
					Filename: filename,
					ErrChan:  eclint.LintContext(ctx, filename, l),
				}

				select {
				case filesErrorsChan <- fr:
					// nominal
				case <-ctx.Done():
				}

			case err, ok := <-errChan:
				if !ok {
					break outer
				}

				log.Error(err, "file channel error")
			case <-ctx.Done():
				break outer
			}
		}
	}()

	return filesErrorsChan
}
