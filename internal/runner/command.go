package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// SplitCommand splits a command line into words like a shell: spaces
// separate words, '...' keeps everything literally, "..." keeps spaces and
// takes \" and \\ as escapes. Outside quotes a backslash is literal, so
// Windows paths need no quoting.
func SplitCommand(line string) ([]string, error) {
	var words []string
	var cur strings.Builder
	inWord := false
	quote := byte(0)
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			} else {
				cur.WriteByte(c)
			}
		case quote == '"':
			switch {
			case c == '"':
				quote = 0
			case c == '\\' && i+1 < len(line) && (line[i+1] == '"' || line[i+1] == '\\'):
				i++
				cur.WriteByte(line[i])
			default:
				cur.WriteByte(c)
			}
		case c == '\'' || c == '"':
			quote = c
			inWord = true
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteByte(c)
			inWord = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unclosed %c quote in %q", quote, line)
	}
	if inWord {
		words = append(words, cur.String())
	}
	if len(words) == 0 {
		return nil, errors.New("the command is empty")
	}
	return words, nil
}

// needsShell says whether a command line uses shell syntax outside quotes
// (&&, ||, |, ;, redirection, environment variables), so it must run
// through the system shell rather than directly.
func needsShell(line string) bool {
	quote := byte(0)
	for i := 0; i < len(line); i++ {
		c := line[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
		case '&', '|', ';', '<', '>', '`':
			return true
		case '$':
			if runtime.GOOS != "windows" {
				return true
			}
		case '%':
			if runtime.GOOS == "windows" {
				return true
			}
		}
	}
	return false
}

// quoteFor quotes a word for the shell a command line goes through.
func quoteFor(word string, windows bool) string {
	if word != "" && !strings.ContainsAny(word, " \t\"'&|<>^()%!;$`*?[]{}~#") {
		return word
	}
	if windows {
		return windowsQuote(word)
	}
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}

// windowsQuote quotes a word for a Windows command line (the C runtime's
// rules, which Go and Node read): in double quotes, a quote is \" and the
// backslashes before it are doubled.
func windowsQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	slashes := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '\\':
			slashes++
		case '"':
			b.WriteString(strings.Repeat(`\`, slashes+1))
			slashes = 0
		default:
			slashes = 0
		}
		b.WriteByte(c)
	}
	b.WriteString(strings.Repeat(`\`, slashes))
	b.WriteByte('"')
	return b.String()
}

// command builds the process for a command line run in dir, with extra
// words added at its end (a -run pattern, a filter). The process gets its
// own process tree handling: cancelling ctx kills the command and every
// process it started.
func command(ctx context.Context, dir, line string, extra []string) (*exec.Cmd, error) {
	words, err := SplitCommand(line)
	if err != nil {
		return nil, err
	}
	windows := runtime.GOOS == "windows"
	var cmd *exec.Cmd
	switch {
	case needsShell(line):
		full := line
		for _, w := range extra {
			full += " " + quoteFor(w, windows)
		}
		cmd = shellCommand(ctx, full)
	default:
		words = withArgs(words, extra)
		prog := words[0]
		path := prog
		if strings.ContainsAny(prog, `/\`) {
			if !filepath.IsAbs(prog) {
				path = filepath.Join(dir, prog)
			}
			if windows && filepath.Ext(path) == "" {
				if p, err := exec.LookPath(path); err == nil {
					path = p
				}
			}
		} else if p, err := exec.LookPath(prog); err == nil {
			path = p
		} else {
			// Not on PATH (a program in this folder is written ./name).
			return nil, fmt.Errorf("%s: not found on PATH", prog)
		}
		ext := strings.ToLower(filepath.Ext(path))
		if windows && (ext == ".cmd" || ext == ".bat") {
			// Batch files run through cmd /C (npx, pnpm, yarn).
			parts := []string{quoteFor(path, true)}
			for _, w := range words[1:] {
				parts = append(parts, quoteFor(w, true))
			}
			cmd = shellCommand(ctx, strings.Join(parts, " "))
		} else {
			cmd = exec.CommandContext(ctx, path, words[1:]...)
		}
	}
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "NO_COLOR=1", "FORCE_COLOR=0")
	treeAttrs(cmd)
	cmd.Cancel = func() error { return killTree(cmd) }
	// Children that keep the output pipes open must not hold Wait forever.
	cmd.WaitDelay = 5 * time.Second
	return cmd, nil
}

// commandText is the command line as it will run, for the log.
func commandText(line string, extra []string) string {
	windows := runtime.GOOS == "windows"
	for _, w := range extra {
		line += " " + quoteFor(w, windows)
	}
	return line
}
