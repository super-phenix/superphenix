package vpc

import "fmt"

// ValidationError marks user errors so handlers can answer 400 instead of 500
type ValidationError struct {
	msg string
}

func (e ValidationError) Error() string {
	return e.msg
}

func validationErrorf(format string, args ...any) ValidationError {
	return ValidationError{msg: fmt.Sprintf(format, args...)}
}
