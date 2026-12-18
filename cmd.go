package manazashi

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

type command struct {
	name    string
	usage   string
	summary string
}

type helpJSONCommand struct {
	Name    string `json:"name"`
	Usage   string `json:"usage"`
	Summary string `json:"summary"`
}

type helpJSONResult struct {
	Usage    string            `json:"usage"`
	Commands []helpJSONCommand `json:"commands"`
}

var commands = []command{
	{name: "help", usage: "mzci help [--format text|json] [COMMAND]", summary: "show command help"},
	{name: "version", usage: "mzci version [--format text|json]", summary: "show build and schema information"},
	{name: "path", usage: "mzci path [--format text|json] [ROOT]", summary: "print the resolved database path"},
	{name: "init", usage: "mzci init [--db RELATIVE_DB] [--force] [--format text|json] [ROOT]", summary: "initialize project config and an empty index"},
	{name: "rebuild", usage: "mzci rebuild [--db DB] [--max-bytes N] [-v|--verbose] [--format text|json] [ROOT]", summary: "atomically rebuild the full index"},
	{name: "update", usage: "mzci update [--db DB] [--max-bytes N] [--adopt] [-v|--verbose] [--format text|json] [ROOT]", summary: "create or incrementally refresh the index"},
	{name: "defs", usage: "mzci defs [--root ROOT|--db DB] [--kind KIND] [--language LANG] [--path QUERY] [--list] [-q|--details] [--format text|json] [QUERY]", summary: "list or find symbol definitions"},
	{name: "outline", usage: "mzci outline [--root ROOT|--db DB] [-q|--details] [--format text|json] PATH", summary: "show symbols in one indexed file"},
	{name: "refs", usage: "mzci refs [--root ROOT|--db DB] [--kind KIND]... [--language LANG] [--path QUERY] [--calls|--ignore-case] [--limit N] [-q|--details] [--format text|json] NAME", summary: "find likely symbol references"},
	{name: "impact", usage: "mzci impact [--root ROOT|--db DB] [--language LANG] [--path QUERY] [--limit N] [--calls] [--summary] [--format text|json] NAME", summary: "estimate change scope from indexed reference candidates"},
	{name: "files", usage: "mzci files [--root ROOT|--db DB] [--language LANG] [--status indexed|skipped|all] [--explain] [--list] [--details] [--format text|json] [QUERY]", summary: "list or find indexed and encoding-skipped files"},
	{name: "sql", usage: "mzci sql [--root ROOT|--db DB] [--format text|json] [SQL]", summary: "run read-only SQL"},
	{name: "show", usage: "mzci show [--root ROOT|--db DB] --line N [--context N] [--format text|json] PATH", summary: "show indexed source around a line"},
	{name: "schema", usage: "mzci schema [--root ROOT|--db DB] [--format text|json]", summary: "show index tables and columns"},
	{name: "stats", usage: "mzci stats [--root ROOT|--db DB] [--format text|json]", summary: "show index table counts"},
	{name: "metrics", usage: "mzci metrics [--root ROOT|--db DB] [--language LANG] [--limit N] [--format text|json] [PATH_QUERY]", summary: "show indexed code metrics"},
	{name: "status", usage: "mzci status [--root ROOT|--db DB] [--format text|json]", summary: "show index metadata, lock state, and freshness"},
	{name: "logs", usage: "mzci logs [--root ROOT|--db DB] [--limit N] [--format text|json]", summary: "show build operation logs"},
}

// Run executes the mzci command with the supplied arguments.
func Run(args []string) error {
	if len(args) == 0 {
		printUsage(os.Stderr)
		return errors.New("missing command")
	}
	if handler := commandHandler(args[0]); handler != nil {
		return handler(args[1:])
	}
	printUsage(os.Stderr)
	return fmt.Errorf("unknown command: %s", args[0])
}

func commandHandler(name string) func([]string) error {
	switch name {
	case "help":
		return cmdHelp
	case "version":
		return cmdVersion
	case "path":
		return cmdPath
	case "init":
		return cmdInit
	case "rebuild":
		return cmdRebuild
	case "update":
		return cmdUpdate
	case "defs":
		return cmdDefs
	case "outline":
		return cmdOutline
	case "refs":
		return cmdRefs
	case "impact":
		return cmdImpact
	case "files":
		return cmdFiles
	case "sql":
		return cmdSQL
	case "show":
		return cmdShow
	case "schema":
		return cmdSchema
	case "stats":
		return cmdStats
	case "metrics":
		return cmdMetrics
	case "status":
		return cmdStatus
	case "logs":
		return cmdLogs
	default:
		return nil
	}
}

func usage() {
	printUsage(os.Stderr)
}

func printUsage(w io.Writer) {
	fmt.Fprintf(w, "usage: %s\n", topLevelUsage())
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Commands:")
	for _, cmd := range commands {
		fmt.Fprintf(w, "  %-8s %s\n", cmd.name, cmd.summary)
	}
}

func topLevelUsage() string {
	names := make([]string, 0, len(commands))
	for _, cmd := range commands {
		names = append(names, cmd.name)
	}
	return fmt.Sprintf("mzci <%s> [options]", strings.Join(names, "|"))
}

func commandUsage(name string) string {
	for _, cmd := range commands {
		if cmd.name == name {
			return "usage: " + cmd.usage
		}
	}
	return "usage: mzci " + name
}

func cmdHelp(args []string) error {
	fs := flag.NewFlagSet("help", flag.ExitOnError)
	formatFlag := fs.String("format", "text", "output format: text or json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return errors.New(commandUsage("help"))
	}
	format, err := parseOutputFormat(*formatFlag)
	if err != nil {
		return err
	}
	if fs.NArg() == 0 {
		if format == outputFormatJSON {
			result := helpJSONResult{Usage: topLevelUsage(), Commands: make([]helpJSONCommand, 0, len(commands))}
			for _, cmd := range commands {
				result.Commands = append(result.Commands, helpJSONCommand{Name: cmd.name, Usage: cmd.usage, Summary: cmd.summary})
			}
			return writeJSON(os.Stdout, result)
		}
		printUsage(os.Stdout)
		return nil
	}
	for _, cmd := range commands {
		if cmd.name == fs.Arg(0) {
			if format == outputFormatJSON {
				return writeJSON(os.Stdout, helpJSONCommand{Name: cmd.name, Usage: cmd.usage, Summary: cmd.summary})
			}
			fmt.Println("usage: " + cmd.usage)
			fmt.Println()
			fmt.Println(cmd.summary)
			return nil
		}
	}
	return fmt.Errorf("unknown command: %s", fs.Arg(0))
}

func cmdVersion(args []string) error {
	fs := flag.NewFlagSet("version", flag.ExitOnError)
	formatFlag := fs.String("format", "text", "output format: text or json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New(commandUsage("version"))
	}
	format, err := parseOutputFormat(*formatFlag)
	if err != nil {
		return err
	}
	info := currentBuildInfo()
	if format == outputFormatJSON {
		schema, err := strconv.ParseInt(schemaVersion, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid schema version %q: %w", schemaVersion, err)
		}
		result := versionJSONResult{
			Commit:        versionCommitPointer(info.commit),
			BuildModified: versionModifiedPointer(info.modified),
			SchemaVersion: schema,
			FileSource:    fileSource,
		}
		return writeJSON(os.Stdout, result)
	}
	fmt.Println("key\tvalue")
	fmt.Printf("commit\t%s\n", info.commit)
	if info.modified != "" {
		fmt.Printf("build_modified\t%s\n", info.modified)
	}
	fmt.Printf("schema_version\t%s\n", schemaVersion)
	fmt.Printf("file_source\t%s\n", fileSource)
	return nil
}

func cmdPath(args []string) error {
	fs := flag.NewFlagSet("path", flag.ExitOnError)
	formatFlag := fs.String("format", "text", "output format: text or json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return errors.New(commandUsage("path"))
	}
	format, err := parseOutputFormat(*formatFlag)
	if err != nil {
		return err
	}
	rootOption := ""
	if fs.NArg() == 1 {
		rootOption = fs.Arg(0)
	}
	path, _, err := resolveDB("", rootOption)
	if err != nil {
		return err
	}
	if format == outputFormatJSON {
		return writeJSON(os.Stdout, struct {
			Path string `json:"path"`
		}{Path: path})
	}
	fmt.Println(path)
	return nil
}
