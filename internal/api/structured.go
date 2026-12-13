package api

import (
	"strings"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/validate"
)

// newStatement is the view of a statement: its keyword and text, and the
// same text split into the catalogue's name and the value after it, so a
// client never splits the text itself.
func newStatement(kw, line string) globalStatement {
	words := strings.Fields(line)
	name, n := "", 1
	if len(words) > 0 {
		if e, m, ok := catalogue.Lookup(words, false); ok {
			name, n = e.Keyword, m
		} else {
			name = strings.ToLower(words[0])
		}
	}
	rest := line
	for i := 0; i < n && i < len(words); i++ {
		rest = strings.TrimLeft(rest, " \t\r\n")
		rest = rest[len(words[i]):]
	}
	value := strings.TrimSpace(rest)
	return globalStatement{Keyword: kw, Text: line, Name: name, Value: &value}
}

// joinStatement is the text of a statement sent as name and value.
func joinStatement(name, value string) string {
	value = strings.TrimSpace(value)
	value = strings.TrimSpace(strings.TrimSuffix(value, ";"))
	if value == "" {
		return name
	}
	return name + " " + value
}

func collapse(s string) string { return strings.Join(strings.Fields(s), " ") }

// statementSource is the statement text of a request that sends text, or
// name and value, or both (which must agree).
func statementSource(path, text, name string, value *string) (string, error) {
	if name == "" {
		if value != nil {
			return "", validate.Errors{invalidValue(path+".name", "value needs a name")}
		}
		return text, nil
	}
	v := ""
	if value != nil {
		v = *value
	}
	joined := joinStatement(name, v)
	if text == "" {
		return joined, nil
	}
	if collapse(text) != collapse(joined) {
		return "", validate.Errors{invalidValue(path, "text and name/value disagree; send one form")}
	}
	return text, nil
}

func (st globalStatement) source(path string) (string, error) {
	return statementSource(path, st.Text, st.Name, st.Value)
}

// statementRequest is the body of POST …/statements.
type statementRequest struct {
	Statement string  `json:"statement"`
	Replace   string  `json:"replace"`
	Name      string  `json:"name"`
	Value     *string `json:"value"`
}

// statementDeleteRequest is the body of DELETE …/statements.
type statementDeleteRequest struct {
	Statement string  `json:"statement"`
	Name      string  `json:"name"`
	Value     *string `json:"value"`
}

// optionItems is the items of a list option, one per value; nil for any
// other option and for the expression form.
func optionItems(m *model.Model, n *model.Option) []string {
	if n.Expr != nil {
		return nil
	}
	space := n.Space
	if space == "" {
		space = "dhcp"
	}
	format, found := "", false
	if o, ok := catalogue.BuiltinOption(space, n.Name); ok {
		format, found = o.Format, true
	} else if m != nil && m.Global != nil {
		for _, it := range m.Global.Body {
			if d, ok := it.(*model.OptionDefinition); ok && strings.EqualFold(d.Space, n.Space) && strings.EqualFold(d.Name, n.Name) {
				format, found = d.Format, true
				break
			}
		}
	}
	if !found || catalogue.OptionType(format).Kind != catalogue.KindList {
		return nil
	}
	items := make([]string, 0, len(n.Values))
	for _, v := range n.Values {
		items = append(items, v.Canonical())
	}
	return items
}

// optionSource is the value text of a request that sends a value, or
// items, or both (which must agree).
func optionSource(path, value string, items []string) (string, error) {
	if items == nil {
		return value, nil
	}
	parts := make([]string, len(items))
	for i, it := range items {
		it = strings.TrimSpace(it)
		if it == "" {
			return "", validate.Errors{invalidValue(path+".items", "an item is empty")}
		}
		parts[i] = it
	}
	joined := strings.Join(parts, ", ")
	if value == "" {
		return joined, nil
	}
	if collapse(value) != collapse(joined) {
		return "", validate.Errors{invalidValue(path, "value and items disagree; send one form")}
	}
	return value, nil
}
