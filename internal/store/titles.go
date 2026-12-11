package store

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// MaxAutoTitleLen is the longest title, in characters, TitleFrom makes.
const MaxAutoTitleLen = 60

var (
	fencedCode = regexp.MustCompile("(?s)```.*?(```|$)")
	mdLink     = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	mention    = regexp.MustCompile(`(^|\s)@[\w.-]+(/[\w.-]+)?`)
	command    = regexp.MustCompile(`^/[\w:.-]+\s*`)
	lineMarks  = regexp.MustCompile(`^\s*(#+|>+|[-*+]|\d+[.)])\s+`)
	sentence   = regexp.MustCompile(`[.!?](\s|$)`)
)

// TitleFrom makes a thread title from its first message: the first sentence
// of its first line of prose, without @repo mentions, a leading /command or
// markdown, at most MaxAutoTitleLen characters (cut at a word). It returns ""
// when nothing is left, such as for a message that is only a command.
func TitleFrom(text string) string {
	text = fencedCode.ReplaceAllString(text, "\n")
	var line string
	for l := range strings.SplitSeq(text, "\n") {
		l = lineMarks.ReplaceAllString(l, "")
		l = command.ReplaceAllString(strings.TrimSpace(l), "")
		l = mention.ReplaceAllString(l, "$1")
		l = mdLink.ReplaceAllString(l, "$1")
		l = strings.NewReplacer("`", "", "**", "", "__", "").Replace(l)
		l = strings.Join(strings.Fields(l), " ")
		if l != "" {
			line = l
			break
		}
	}
	if loc := sentence.FindStringIndex(line); loc != nil {
		end := loc[0]
		if line[end] != '.' {
			end++ // keep ? and !
		}
		line = line[:end]
	}
	return shortTitle(line)
}

// CleanTitle tidies a title a model wrote: its first line, without quotes,
// markdown or a "Title:" label, cut as TitleFrom cuts. It returns "" when
// nothing is left.
func CleanTitle(reply string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(reply), "\n")
	line = strings.NewReplacer("`", "", "**", "", "__", "", "#", "").Replace(line)
	line = strings.TrimSpace(line)
	if l, ok := strings.CutPrefix(strings.ToLower(line), "title:"); ok {
		line = line[len(line)-len(l):]
	}
	line = strings.Trim(strings.TrimSpace(line), "\"'“”‘’")
	return shortTitle(strings.Join(strings.Fields(line), " "))
}

// shortTitle trims line's trailing punctuation, cuts it to MaxAutoTitleLen at
// a word and capitalises it.
func shortTitle(line string) string {
	line = strings.TrimRight(line, " .,;:")
	if utf8.RuneCountInString(line) > MaxAutoTitleLen {
		runes := []rune(line)[:MaxAutoTitleLen]
		cut := string(runes)
		if i := strings.LastIndex(cut, " "); i > MaxAutoTitleLen/2 {
			cut = cut[:i]
		}
		line = strings.TrimRight(cut, " .,;:") + "…"
	}
	if r, n := utf8.DecodeRuneInString(line); n > 0 {
		line = string(unicode.ToUpper(r)) + line[n:]
	}
	return line
}

// SetTitleIfDefault titles a thread still called DefaultTitle, and records a
// thread_title event so open views follow. A thread already named, by the
// user or before, is left alone: it returns ErrNotFound and no event.
func (s *Store) SetTitleIfDefault(ctx context.Context, threadID int64, title string) (Event, error) {
	return s.SetTitleIf(ctx, threadID, DefaultTitle, title)
}

// SetTitleIf titles a thread whose title is still want, as SetTitleIfDefault
// does: a thread renamed since returns ErrNotFound and no event.
func (s *Store) SetTitleIf(ctx context.Context, threadID int64, want, title string) (Event, error) {
	title, err := normalizeTitle(title, "")
	if err != nil {
		return Event{}, err
	}
	payload, err := json.Marshal(map[string]string{"title": title})
	if err != nil {
		return Event{}, err
	}
	var e Event
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var id int64
		err := tx.QueryRow(ctx,
			`UPDATE threads SET title = $2 WHERE id = $1 AND title = $3 AND deleted_at IS NULL RETURNING id`,
			threadID, title, want).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		e, err = appendEvent(ctx, tx, threadID, nil, "thread_title", payload)
		return err
	})
	return e, err
}
