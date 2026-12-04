package setup

import (
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"golang.org/x/term"

	kberrors "github.com/mdwitr0/kb/internal/errors"
)

type Choice struct {
	Label   string
	Detail  string
	Checked bool
}

type termUI struct {
	in    io.Reader
	out   io.Writer
	color bool
}

func newTermUI(in io.Reader, out io.Writer, enableColor bool) *termUI {
	return &termUI{
		in:    in,
		out:   out,
		color: enableColor && os.Getenv("NO_COLOR") == "",
	}
}

func (u *termUI) bold(s string) string {
	if !u.color {
		return s
	}
	return "\x1b[1m" + s + "\x1b[0m"
}

func (u *termUI) cyan(s string) string {
	if !u.color {
		return s
	}
	return "\x1b[36m" + s + "\x1b[0m"
}

func (u *termUI) green(s string) string {
	if !u.color {
		return s
	}
	return "\x1b[32m" + s + "\x1b[0m"
}

func (u *termUI) dim(s string) string {
	if !u.color {
		return s
	}
	return "\x1b[2m" + s + "\x1b[0m"
}

func (u *termUI) yellow(s string) string {
	if !u.color {
		return s
	}
	return "\x1b[33m" + s + "\x1b[0m"
}

func (u *termUI) withRawInput(fn func() error) error {
	if f, ok := u.in.(*os.File); ok {
		fd := int(f.Fd())
		if term.IsTerminal(fd) {
			oldState, err := term.MakeRaw(fd)
			if err != nil {
				return err
			}
			defer func() { _ = term.Restore(fd, oldState) }()
		}
	}
	return fn()
}

func (u *termUI) selectOne(title string, hint string, items []Choice, defaultIdx int) (int, error) {
	if len(items) == 0 {
		return 0, kberrors.ErrInvalidArguments
	}
	cur := defaultIdx
	if cur < 0 || cur >= len(items) {
		cur = 0
	}

	var selected int
	err := u.withRawInput(func() error {
		linesRendered := 0
		render := func() {
			if linesRendered > 0 {
				_, _ = fmt.Fprintf(u.out, "\x1b[%dA\r\x1b[J", linesRendered)
			}
			var lines []string
			lines = append(lines, fmt.Sprintf("? %s %s", u.bold(title), u.dim(hint)))
			for i, item := range items {
				cursor := "  "
				label := item.Label
				if i == cur {
					cursor = u.cyan("❯ ")
					label = u.cyan(u.bold(item.Label))
				}
				if item.Detail != "" {
					lines = append(lines, fmt.Sprintf("  %s%s %s", cursor, label, u.dim("— "+item.Detail)))
				} else {
					lines = append(lines, fmt.Sprintf("  %s%s", cursor, label))
				}
			}
			_, _ = io.WriteString(u.out, strings.Join(lines, "\r\n")+"\r\n")
			linesRendered = len(lines)
		}

		render()
		for {
			ev, rerr := readKey(u.in)
			if rerr != nil {
				return rerr
			}
			switch ev {
			case keyUp:
				cur = (cur - 1 + len(items)) % len(items)
				render()
			case keyDown:
				cur = (cur + 1) % len(items)
				render()
			case keyEnter:
				if linesRendered > 0 {
					_, _ = fmt.Fprintf(u.out, "\x1b[%dA\r\x1b[J", linesRendered)
				}
				_, _ = fmt.Fprintf(u.out, "%s %s: %s\r\n", u.green("✓"), u.bold(title), u.cyan(items[cur].Label))
				selected = cur
				return nil
			case keyCancel:
				_, _ = io.WriteString(u.out, "\r\n")
				return kberrors.ErrCanceled
			}
		}
	})
	return selected, err
}

func (u *termUI) selectMulti(title string, hint string, emptyWarn string, items []Choice) ([]int, error) {
	if len(items) == 0 {
		return nil, kberrors.ErrInvalidArguments
	}
	checked := make([]bool, len(items))
	for i, it := range items {
		checked[i] = it.Checked
	}
	cur := 0
	showWarn := false

	var chosen []int
	err := u.withRawInput(func() error {
		linesRendered := 0
		render := func() {
			if linesRendered > 0 {
				_, _ = fmt.Fprintf(u.out, "\x1b[%dA\r\x1b[J", linesRendered)
			}
			var lines []string
			lines = append(lines, fmt.Sprintf("? %s %s", u.bold(title), u.dim(hint)))
			for i, item := range items {
				cursor := "  "
				if i == cur {
					cursor = u.cyan("❯ ")
				}
				box := "[ ]"
				padded := padRightRunes(item.Label, 19)
				label := padded
				if checked[i] {
					box = u.green("[✓]")
					label = u.bold(padded)
				}
				if item.Detail != "" {
					lines = append(lines, fmt.Sprintf("  %s%s %s %s", cursor, box, label, u.dim(item.Detail)))
				} else {
					lines = append(lines, fmt.Sprintf("  %s%s %s", cursor, box, strings.TrimRight(label, " ")))
				}
			}
			if showWarn {
				lines = append(lines, "    "+u.yellow(emptyWarn))
			}
			_, _ = io.WriteString(u.out, strings.Join(lines, "\r\n")+"\r\n")
			linesRendered = len(lines)
		}

		render()
		for {
			ev, rerr := readKey(u.in)
			if rerr != nil {
				return rerr
			}
			switch ev {
			case keyUp:
				cur = (cur - 1 + len(items)) % len(items)
				render()
			case keyDown:
				cur = (cur + 1) % len(items)
				render()
			case keySpace:
				checked[cur] = !checked[cur]
				showWarn = false
				render()
			case keyToggleAll:
				allOn := true
				for _, c := range checked {
					if !c {
						allOn = false
						break
					}
				}
				for i := range checked {
					checked[i] = !allOn
				}
				showWarn = false
				render()
			case keyEnter:
				var idxs []int
				var names []string
				for i, c := range checked {
					if c {
						idxs = append(idxs, i)
						names = append(names, items[i].Label)
					}
				}
				if len(idxs) == 0 {
					showWarn = true
					render()
					continue
				}
				if linesRendered > 0 {
					_, _ = fmt.Fprintf(u.out, "\x1b[%dA\r\x1b[J", linesRendered)
				}
				_, _ = fmt.Fprintf(u.out, "%s %s: %s\r\n", u.green("✓"), u.bold(title), u.cyan(strings.Join(names, ", ")))
				chosen = idxs
				return nil
			case keyCancel:
				_, _ = io.WriteString(u.out, "\r\n")
				return kberrors.ErrCanceled
			}
		}
	})
	return chosen, err
}

func (u *termUI) confirm(prompt string, defaultYes bool, ru bool) (bool, error) {
	yesWord, noWord := "Yes", "No"
	if ru {
		yesWord, noWord = "Да", "Нет"
	}
	ans := defaultYes
	err := u.withRawInput(func() error {
		render := func() {
			var yesPart, noPart string
			if ans {
				yesPart = u.cyan(u.bold("❯ " + yesWord))
				noPart = u.dim("  " + noWord)
			} else {
				yesPart = u.dim("  " + yesWord)
				noPart = u.cyan(u.bold("❯ " + noWord))
			}
			_, _ = fmt.Fprintf(u.out, "\r\x1b[J? %s  %s   %s %s", u.bold(prompt), yesPart, noPart, u.dim("(←/→, Enter)"))
		}
		render()
		for {
			ev, rerr := readKey(u.in)
			if rerr != nil {
				return rerr
			}
			switch ev {
			case keyLeft, keyRight, keyUp, keyDown, keySpace:
				ans = !ans
				render()
				continue
			case keyYes:
				ans = true
			case keyNo:
				ans = false
			case keyEnter:
			case keyCancel:
				_, _ = io.WriteString(u.out, "\r\n")
				return kberrors.ErrCanceled
			default:
				continue
			}
			chosen := noWord
			if ans {
				chosen = yesWord
			}
			_, _ = fmt.Fprintf(u.out, "\r\x1b[J%s %s: %s\r\n", u.green("✓"), u.bold(prompt), u.cyan(chosen))
			return nil
		}
	})
	return ans, err
}

func (u *termUI) readLine(prompt string) (string, error) {
	_, _ = fmt.Fprintf(u.out, "? %s: ", u.bold(prompt))
	var b strings.Builder
	var one [1]byte
	for {
		_, err := u.in.Read(one[:])
		if err != nil {
			if err == io.EOF && b.Len() > 0 {
				break
			}
			if err == io.EOF {
				return "", kberrors.ErrCanceled
			}
			return "", err
		}
		if one[0] == 3 || one[0] == 4 {
			return "", kberrors.ErrCanceled
		}
		if one[0] == '\n' {
			break
		}
		if one[0] != '\r' {
			b.WriteByte(one[0])
		}
	}
	val := strings.TrimSpace(b.String())
	_, _ = fmt.Fprintf(u.out, "%s %s: %s\r\n", u.green("✓"), u.bold(prompt), u.cyan(val))
	return val, nil
}

func padRightRunes(s string, width int) string {
	n := utf8.RuneCountInString(s)
	if n >= width {
		return s
	}
	return s + strings.Repeat(" ", width-n)
}
