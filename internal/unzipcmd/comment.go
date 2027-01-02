package unzipcmd

import (
	"bytes"
	"io"
)

// What Info-ZIP writes at a pause in a comment: its prompt, and the line
// that covers the prompt once a key is pressed.
const (
	pausePrompt = "--- Press `Q' to quit, or any other key to continue ---"
	pauseHidden = "\r                                                         \r"
)

// The bytes of a comment that are not displayed as they are: the escape
// character, and the one Info-ZIP pauses at.
const (
	escape = 0x1b
	pause  = 0x13
)

// remark is the comment of an archive's end record, or of a member's
// header: as much of it as the file has, and whether the file ends before
// the comment does.
type remark struct {
	text []byte
	cut  bool
}

// What Info-ZIP says of an archive's comment the file ends in.
const commentCut = "\ncaution:  zipfile comment truncated\n"

// showing is the display of a comment: where it is written, what of it is
// not written yet, and whether the display stands at the start of a line,
// as it does after the line that names the archive.
type showing struct {
	out   io.Writer
	text  []byte
	start bool
}

// flush writes what is not written yet.
func (s *showing) flush() {
	if len(s.text) == 0 {
		return
	}

	s.start = s.text[len(s.text)-1] == '\n'
	_, _ = s.out.Write(s.text)
	s.text = s.text[:0]
}

// prompt writes Info-ZIP's prompt and what covers it, on a line of their
// own. They leave the display at the start of a line, on whichever stream
// that was.
func (s *showing) prompt(out io.Writer) {
	s.flush()

	if !s.start {
		_, _ = io.WriteString(out, "\n")
	}

	_, _ = io.WriteString(out, pausePrompt+pauseHidden)
	s.start = true
}

// display writes a comment as Info-ZIP displays one after the name of its
// archive: up to its first NUL byte, without its carriage returns, an
// escape character as "^[", and with a line feed after it when the display
// is not at the start of a line. A pause byte is not written. Where the
// run extracts, which pauses says, Info-ZIP stops at one, after the line
// feed that follows it when one does, with a prompt on standard error that
// it covers when a key is pressed: this command writes both and waits for
// no key. After a comment that is cut short Info-ZIP adds no line feed.
func (r remark) display(stdout, stderr io.Writer, pauses bool) {
	comment, _, _ := bytes.Cut(r.text, []byte{0})
	comment = bytes.ReplaceAll(comment, []byte{'\r'}, nil)

	shown := showing{out: stdout, text: make([]byte, 0, len(comment)+1), start: true}

	for index := 0; index < len(comment); index++ {
		switch char := comment[index]; char {
		case escape:
			shown.text = append(shown.text, '^', '[')
		case pause:
			if index+1 < len(comment) && comment[index+1] == '\n' {
				shown.text = append(shown.text, '\n')
				index++
			}

			if pauses {
				shown.prompt(stderr)
			}
		default:
			shown.text = append(shown.text, char)
		}
	}

	shown.flush()

	if !r.cut && !shown.start {
		_, _ = io.WriteString(stdout, "\n")
	}
}

// archived displays the comment of an archive, and says of one that is cut
// short that it is, on standard error, after an empty line, as Info-ZIP
// does: a warning, and that status.
func (r remark) archived(stdout, stderr io.Writer, pauses bool) int {
	r.display(stdout, stderr, pauses)

	if !r.cut {
		return ExitOK
	}

	_, _ = io.WriteString(stderr, commentCut)

	return ExitWarning
}
