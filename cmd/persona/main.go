// Command persona is the persona-layer tool; subcommands are registered in
// the commands table.
package main

import (
	"fmt"
	"os"
	"sort"
)

var commands = map[string]func(args []string) int{
	"count":    runCount,
	"eval":     runEval,
	"lint":     runLint,
	"memory":   runMemory,
	"remember": runRemember,
	"review":   runReview,
	"shadow":   runShadow,
}

func main() { os.Exit(run(os.Args[1:])) }

func run(args []string) int {
	if len(args) == 0 {
		return usage()
	}
	cmd, ok := commands[args[0]]
	if !ok {
		fmt.Fprintf(os.Stderr, "persona: unknown subcommand %q\n", args[0])
		return usage()
	}
	return cmd(args[1:])
}

func usage() int {
	names := make([]string, 0, len(commands))
	for n := range commands {
		names = append(names, n)
	}
	sort.Strings(names)
	fmt.Fprintf(os.Stderr, "usage: persona <%v> [flags]\n", names)
	return 2
}
