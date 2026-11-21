// Package validate holds the L1 checks on API request values: parsers that
// turn request strings into model values, and the guard that refuses a masked
// secret. Its errors carry a field path and code for problem+json bodies.
package validate

import "strings"

// FieldError is one refused field. Path locates it in the request (for
// example "body[3].mac"); Code is a stable machine-readable reason; Message
// is for people. A Message never repeats a secret value.
type FieldError struct {
	Path    string `json:"path"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Errors is a list of refused fields. A nil Errors means the input is valid.
type Errors []FieldError

// Error joins the field errors as "path: message" separated by "; ".
func (e Errors) Error() string {
	parts := make([]string, len(e))
	for i, f := range e {
		parts[i] = f.Path + ": " + f.Message
	}
	return strings.Join(parts, "; ")
}

func fieldErr(path, code, msg string) Errors {
	return Errors{{Path: path, Code: code, Message: msg}}
}
