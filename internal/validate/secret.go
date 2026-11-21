package validate

import (
	"reflect"
	"strconv"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// CodeMaskedSecret is the code for a secret that still holds model.Redacted.
const CodeMaskedSecret = "masked_secret"

var secretType = reflect.TypeFor[model.Secret]()

// RefuseMasked walks v (a model item, tree or slice of either) and reports
// every model.Secret equal to model.Redacted: a client echoing a read-back
// body must not overwrite the stored secret with its mask. Paths start at
// path and use lower-case field names and [i] indexes; the argument list of
// a named parameter is shown under the parameter's name (for example
// "body[3].body[0].secret"). Messages never contain secret values.
func RefuseMasked(path string, v any) Errors {
	var errs Errors
	walkMasked(reflect.ValueOf(v), path, &errs)
	return errs
}

func walkMasked(v reflect.Value, path string, errs *Errors) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			walkMasked(v.Elem(), path, errs)
		}
	case reflect.String:
		if v.Type() == secretType && v.String() == model.Redacted {
			*errs = append(*errs, FieldError{Path: path, Code: CodeMaskedSecret,
				Message: "the masked placeholder is not a secret; send the real value or omit the field"})
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			walkMasked(v.Index(i), path+"["+strconv.Itoa(i)+"]", errs)
		}
	case reflect.Struct:
		t := v.Type()
		for i := range t.NumField() {
			f := t.Field(i)
			name := lowerFirst(f.Name)
			sub := path + "." + name
			if f.Name == "Args" {
				if n := v.FieldByName("Name"); n.IsValid() && n.Kind() == reflect.String && n.String() != "" {
					sub = path + "." + n.String()
					if a := v.Field(i); a.Kind() == reflect.Slice && a.Len() == 1 {
						walkMasked(a.Index(0), sub, errs)
						continue
					}
				}
			}
			walkMasked(v.Field(i), sub, errs)
		}
	}
}

func lowerFirst(s string) string {
	if s == "" || s[0] < 'A' || s[0] > 'Z' {
		return s
	}
	return string(s[0]+'a'-'A') + s[1:]
}
