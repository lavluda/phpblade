// Package blade renders a subset of Laravel Blade templates in Go, evaluating the
// PHP expressions in them, so that a Go program can reuse a PHP application's
// templates unchanged.
package blade

import "strings"

// BladeError represents a template compilation or evaluation error.
// Messages match the PHP exception texts where PHP has one.
type BladeError struct {
	Message string
	Err     error // the cause, when a view failed while rendering
}

func NewError(message string) *BladeError {
	return &BladeError{Message: message}
}

func (e *BladeError) Error() string {
	return e.Message
}

// Unwrap gives errors.Is and errors.As the cause, such as an error returned by
// a function of Env.
func (e *BladeError) Unwrap() error {
	return e.Err
}

// Escape implements PHP e(): htmlspecialchars($value, ENT_QUOTES, 'UTF-8').
func Escape(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	for _, ch := range text {
		switch ch {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\'':
			b.WriteString("&#039;")
		default:
			b.WriteRune(ch)
		}
	}
	return b.String()
}
