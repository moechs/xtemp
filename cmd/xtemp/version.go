package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"runtime"
	"strings"

	"github.com/moechs/xtemp/internal/version"
)

type versionOutput struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"build_date"`
	GoVersion string `json:"go_version"`
	OS        string `json:"os"`
	Arch      string `json:"arch"`
}

func versionInfo() string { return version.Version }
func commitInfo() string  { return version.Commit }

func currentVersion() versionOutput {
	return versionOutput{
		Version:   version.Version,
		Commit:    version.Commit,
		BuildDate: version.BuildDate,
		GoVersion: runtime.Version(),
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
	}
}

func runVersion(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {}
	format := fs.String("format", "table", "output format: table or json")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			writeVersionHelp(stdout)
			return 0
		}
		fmt.Fprintf(stderr, "Run \"xtemp version --help\" for usage.\n")
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "unexpected arguments: %v\n", fs.Args())
		return 2
	}
	out := currentVersion()
	switch strings.ToLower(strings.TrimSpace(*format)) {
	case "table":
		fmt.Fprintf(stdout, "xtemp %s\ncommit:      %s\nbuild date:  %s\ngo:          %s\nplatform:    %s/%s\n",
			out.Version, out.Commit, out.BuildDate, out.GoVersion, out.OS, out.Arch)
	case "json":
		if err := json.NewEncoder(stdout).Encode(out); err != nil {
			fmt.Fprintf(stderr, "failed to write version output: %v\n", err)
			return 1
		}
	default:
		fmt.Fprintf(stderr, "invalid --format %q (want table or json)\n", *format)
		return 2
	}
	return 0
}

func writeVersionHelp(w io.Writer) {
	fmt.Fprint(w, `Usage: xtemp version [--format table|json]

Show version, commit, build date, Go version and platform information.
`)
}

func helpRequested(args []string) bool {
	for _, arg := range args {
		if arg == "-h" || arg == "--help" {
			return true
		}
	}
	return false
}
