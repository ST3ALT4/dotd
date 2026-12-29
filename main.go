package main

import (
	"fmt"
	"os"
	"slices"

	"github.com/ST3ALT4/dotd/src"
)

const usage = `dotd - keeps ~/Downloads organised

Usage:
  dotd start       start the daemon in the background
  dotd stop        stop the daemon (a file being copied keeps its original)
  dotd reload      rescan ~/Downloads against dotd.yaml
  dotd status      show whether it is running / starts on boot
  dotd install     start on boot (systemd user service) and start now
  dotd uninstall   stop the service and remove start-on-boot
  dotd run         run in the foreground (used by systemd)
`

func main() {
	if len(os.Args) < 2 {
		fmt.Print(usage)
		os.Exit(1)
	}

	command, err := parseCommand(os.Args[1:])
	if err != nil {
		fail(err)
	}

	switch command {
	case "run":
		err = src.Run()
	case "start":
		err = src.Start()
	case "stop":
		err = src.Stop()
	case "reload":
		err = src.Reload()
	case "status":
		src.Status()
	case "install":
		err = src.Install()
	case "uninstall":
		err = src.Uninstall()
	case "help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", command, usage)
		os.Exit(1)
	}

	if err != nil {
		fail(err)
	}
}

func parseCommand(args []string) (string, error) {
	if slices.ContainsFunc(args, asksForHelp) {
		return "help", nil
	}
	if len(args) > 1 {
		return "", fmt.Errorf("unexpected argument %q (see: dotd help)", args[1])
	}
	return args[0], nil
}

func asksForHelp(arg string) bool {
	return arg == "help" || arg == "-h" || arg == "--help"
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}
