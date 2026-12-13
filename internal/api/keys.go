package api

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/validate"
)

// RegisterKeysZones registers the TSIG key and DNS zone routes. Keys and
// zones are found by id at any depth (groups included): dhcpd keeps one
// file-wide table of each, whatever scope declares them.
func (s *Server) RegisterKeysZones() {
	s.HandleFunc("GET /v1/keys", s.handleKeyList)
	s.HandleFunc("GET /v1/keys/{id}", s.handleKeyGet)
	s.HandleFunc("GET /v1/zones", s.handleZoneList)
	s.HandleFunc("GET /v1/zones/{id}", s.handleZoneGet)
	s.registerWrites("/v1/keys")
	s.registerWrites("/v1/zones")
}

// codeZoneNoServer is the error code of a zone write that would leave the
// zone with neither a primary nor a secondary (D8).
const codeZoneNoServer = "zone_no_server"

func keyPath(id string) string  { return "/v1/keys/" + id }
func zonePath(id string) string { return "/v1/zones/" + id }

// keyID is the form of a key name dhcpd compares: ASCII case folded
// (omapip/auth.c do_case_hash), as semantic.References does.
func keyID(name string) string {
	b := []byte(name)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// zoneID is the form of a zone name dhcpd compares: ASCII case folded
// (common/dns.c dns_zone hash, do_case_hash) and without the trailing dot
// dhcpd appends to a name lacking one (common/parse.c ZONE).
func zoneID(name string) string { return strings.TrimSuffix(keyID(name), ".") }

// declAt is a key or zone found in a model: the item, the label of its
// enclosing region (viewParent), and its place in that region's
// Body.
type declAt struct {
	it     any
	parent string
	body   reflect.Value
	index  int
}

// findDecls returns the keys (key set) or zones of m named id (keyID or
// zoneID), at any depth, in model order.
func findDecls(m *model.Model, key bool, id string) []declAt {
	var out []declAt
	walkRegions(m, func(it any, parent string, body reflect.Value, i int) bool {
		switch n := it.(type) {
		case *model.Key:
			if key && (id == "" || keyID(n.Name) == id) {
				out = append(out, declAt{n, viewParent(m, n), body, i})
			}
			return false
		case *model.Zone:
			if !key && (id == "" || zoneID(n.Name) == id) {
				out = append(out, declAt{n, viewParent(m, n), body, i})
			}
			return false
		}
		return true
	})
	return out
}

// findDeclByID is the key (key set) or zone of m with the given id: a 400
// for a malformed id or one of another kind, a 404 when no entity has it.
func findDeclByID(m *model.Model, key bool, id string) (declAt, error) {
	kind := model.KindZone
	if key {
		kind = model.KindKey
	}
	it, err := entityByID(m, id, kind)
	if err != nil {
		return declAt{}, err
	}
	for _, d := range findDecls(m, key, "") {
		if d.it == it {
			return d, nil
		}
	}
	return declAt{}, notFound()
}

func findKeyByID(m *model.Model, id string) (declAt, error) { return findDeclByID(m, true, id) }

// param is the first statement named name of a key or zone body.
func param[T model.Item](body []T, name string) (int, *model.Param) {
	for i, it := range body {
		if p, ok := any(it).(*model.Param); ok && p.Name == name {
			return i, p
		}
	}
	return -1, nil
}

// keyView is the key resource: the secret is never shown, only masked.
func keyView(d declAt) map[string]any {
	k := d.it.(*model.Key)
	v := map[string]any{"id": k.ID, "name": k.Name, "algorithm": nil, "secret": nil, "parent": d.parent, "comments": comments(k.Comments)}
	if _, p := param(k.Body, "algorithm"); p != nil && len(p.Args) == 1 {
		v["algorithm"] = p.Args[0].Canonical()
	}
	if _, p := param(k.Body, "secret"); p != nil {
		v["secret"] = model.Redacted
	}
	return v
}

// zoneView is the zone resource of d in m: key_name is the name of the key
// the zone holds, key the id of the key of m that name stands for (dhcpd's
// case folding), null when no key is declared with it.
func zoneView(d declAt, m *model.Model) map[string]any {
	z := d.it.(*model.Zone)
	list := func(name string) []string {
		out := []string{}
		if _, p := param(z.Body, name); p != nil {
			for _, a := range p.Args {
				out = append(out, a.Canonical())
			}
		}
		return out
	}
	v := map[string]any{"id": z.ID, "name": z.Name, "primary": list("primary"), "secondary": list("secondary"), "key": nil, "key_name": nil,
		"parent": d.parent, "comments": comments(z.Comments)}
	if _, p := param(z.Body, "key"); p != nil && len(p.Args) == 1 {
		name := strings.Trim(p.Args[0].Canonical(), `"`)
		v["key_name"] = name
		if ks := findDecls(m, true, keyID(name)); len(ks) > 0 {
			v["key"] = ks[0].it.(*model.Key).ID
		}
	}
	return v
}

func keyResource(id string) func(*model.Model) (map[string]any, error) {
	return func(m *model.Model) (map[string]any, error) {
		d, err := findKeyByID(m, id)
		if err != nil {
			return map[string]any{"id": id}, nil
		}
		return keyView(d), nil
	}
}

func zoneResource(id string) func(*model.Model) (map[string]any, error) {
	return func(m *model.Model) (map[string]any, error) {
		d, err := findDeclByID(m, false, id)
		if err != nil {
			return map[string]any{"id": id}, nil
		}
		return zoneView(d, m), nil
	}
}

func keyView0(pv []string, _ plannedOp) func(*model.Model) (map[string]any, error) {
	return keyResource(pv[0])
}

func zoneView0(pv []string, _ plannedOp) func(*model.Model) (map[string]any, error) {
	return zoneResource(pv[0])
}

// keyRequest is the body of POST and PATCH /v1/keys. The secret is
// write-only base64; name is the identity, read-only on PATCH.
type keyRequest struct {
	ID        json.RawMessage `json:"id"`
	Name      *string         `json:"name"`
	Algorithm *string         `json:"algorithm"`
	Secret    *string         `json:"secret"`
	Parent    json.RawMessage `json:"parent"`
	Comments  json.RawMessage `json:"comments"`
}

// zoneRequest is the body of POST and PATCH /v1/zones. Key is the id of the
// key the zone uses (null removes it); name is read-only on PATCH.
type zoneRequest struct {
	ID        json.RawMessage `json:"id"`
	Name      *string         `json:"name"`
	Primary   *[]string       `json:"primary"`
	Secondary *[]string       `json:"secondary"`
	Key       json.RawMessage `json:"key"`
	Parent    json.RawMessage `json:"parent"`
	Comments  json.RawMessage `json:"comments"`
}

func invalidValue(path, msg string) validate.FieldError {
	return validate.FieldError{Path: path, Code: "invalid_value", Message: msg}
}

// keyNameErr checks a key name: the text dhcpd's key-name grammar takes
// once quoted, so no quote, backslash or control character.
func keyNameErr(path, name string) validate.Errors {
	if name == "" || len(name) > 255 || strings.ContainsFunc(name, func(r rune) bool { return r == '"' || r == '\\' || r < ' ' || r == 0x7f }) {
		return validate.Errors{invalidValue(path, path+" must be a key name: 1 to 255 characters, no quote, backslash or control character")}
	}
	return nil
}

// wordErr checks a zone name or server: one word of letters, digits, '.',
// '-', '_' (and ':' when colon is set), which the grammar then checks.
func wordErr(path, s string, colon bool) validate.Errors {
	ok := s != "" && len(s) <= 255 && !strings.ContainsFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_' || colon && r == ':')
	})
	if !ok {
		return validate.Errors{invalidValue(path, path+" must be a host name or address")}
	}
	return nil
}

// keyFieldErrs checks the algorithm (an entry of catalogue.TSIGAlgorithms)
// and the secret (non-empty standard base64) when given. No message
// quotes the secret.
func keyFieldErrs(req keyRequest) validate.Errors {
	var errs validate.Errors
	if req.Algorithm != nil && !slices.Contains(catalogue.TSIGAlgorithms, *req.Algorithm) {
		errs = append(errs, invalidValue("algorithm", "algorithm must be one of "+strings.Join(catalogue.TSIGAlgorithms, ", ")))
	}
	if req.Secret != nil && *req.Secret != model.Redacted {
		if b, err := base64.StdEncoding.DecodeString(*req.Secret); err != nil || len(b) == 0 {
			errs = append(errs, invalidValue("secret", "secret must be non-empty base64"))
		}
	}
	return errs
}

// declRequestErrs are the read-only and comments errors of a key or zone
// request.
func declRequestErrs(id json.RawMessage, name *string, parent, cs json.RawMessage, patch bool) validate.Errors {
	var errs validate.Errors
	if id != nil {
		errs = append(errs, readOnly("id"))
	}
	if patch && name != nil {
		errs = append(errs, readOnly("name"))
	}
	if parent != nil {
		errs = append(errs, readOnly("parent"))
	}
	if cs != nil {
		errs = append(errs, commentsReadOnly())
	}
	return errs
}

// parseDecl imports src (one key or zone declaration) and returns its
// item; the message never quotes the text, which may hold a secret.
func parseDecl(src, what string) (any, error) {
	m, _, err := model.FromFileNoSemantic(src)
	if err != nil || len(m.Global.Body) != 1 {
		return nil, validate.Errors{{Code: validate.CodeInvalidStatement, Message: "the " + what + " is refused by the dhcpd.conf grammar"}}
	}
	return m.Global.Body[0], nil
}

// keyParams are the algorithm and secret statements of a key with alg and
// secret (each defaulted when empty), through the importer.
func keyParams(alg, secret string) (algP, secP *model.Param, err error) {
	it, err := parseDecl("key k {\n\talgorithm "+cmpOr(alg, "hmac-sha256")+";\n\tsecret "+cmpOr(secret, "AAAA")+";\n}\n", "key")
	if err != nil {
		return nil, nil, err
	}
	k := it.(*model.Key)
	_, algP = param(k.Body, "algorithm")
	_, secP = param(k.Body, "secret")
	return algP, secP, nil
}

// setParam sets the statement name of body to p's arguments, appending p
// when absent; a nil p removes it.
func setParam[T model.Item](body []T, name string, p *model.Param) []T {
	i, old := param(body, name)
	switch {
	case p == nil && old != nil:
		return slices.Delete(body, i, i+1)
	case p == nil:
		return body
	case old != nil:
		old.Args = p.Args
		return body
	}
	return append(body, any(p).(T))
}

// keyHolder is the index of the top-level item that is, or holds, the first
// declaration of the key id; -1 when none.
func keyHolder(g *model.Global, id string) int {
	return slices.IndexFunc(g.Body, func(it model.GlobalItem) bool {
		return len(findDecls(&model.Model{Global: &model.Global{Body: []model.GlobalItem{it}}}, true, id)) > 0
	})
}

// namesKey reports whether p is a one-argument parameter naming the key id.
func namesKey(p *model.Param, id string) bool {
	return p != nil && len(p.Args) == 1 && keyID(strings.Trim(p.Args[0].Canonical(), `"`)) == id
}

// zoneUsers are the zones of m, at any depth, that use the key id.
func zoneUsers(m *model.Model, id string) []string {
	var out []string
	for _, d := range findDecls(m, false, "") {
		z := d.it.(*model.Zone)
		if _, p := param(z.Body, "key"); namesKey(p, id) {
			out = append(out, z.Name)
		}
	}
	return out
}

// omapiKeyUsers are the omapi-key statements of m, at any depth, that name
// the key id (D7), each given as "omapi-key in <scope>".
func omapiKeyUsers(m *model.Model, id string) []string {
	var out []string
	walkRegions(m, func(it any, parent string, _ reflect.Value, _ int) bool {
		if p, ok := it.(*model.Param); ok && p.Name == "omapi-key" && namesKey(p, id) {
			scope := parent
			if scope == "Global" {
				scope = "global"
			}
			out = append(out, "omapi-key in "+scope)
		}
		return true
	})
	return out
}

// usesKey reports whether the top-level item it is, or holds, a user of
// the key id: a zone naming it or an omapi-key statement.
func usesKey(it model.GlobalItem, id string) bool {
	one := &model.Model{Global: &model.Global{Body: []model.GlobalItem{it}}}
	return len(zoneUsers(one, id)) > 0 || len(omapiKeyUsers(one, id)) > 0
}

func isSetting(it model.GlobalItem) bool {
	switch it.(type) {
	case *model.Option, *model.Param, *model.Permit, *model.OptionSpace, *model.OptionDefinition:
		return true
	}
	return false
}

// placeKey inserts k at the top level before the first top-level item that
// uses it (a zone or an omapi-key statement naming it must follow it); with
// none, after the last top-level key, else after the global settings, else
// first.
func placeKey(g *model.Global, k *model.Key) {
	id := keyID(k.Name)
	at := slices.IndexFunc(g.Body, func(it model.GlobalItem) bool { return usesKey(it, id) })
	if at >= 0 {
		g.Body = slices.Insert(g.Body, at, model.GlobalItem(k))
		return
	}
	g.Body = insertAfter(g.Body, model.GlobalItem(k), func(it model.GlobalItem) bool { _, ok := it.(*model.Key); return ok }, isSetting, false)
}

// placeZone inserts z at the top level after the last top-level zone, else
// after the last top-level key, else after the global settings, else first;
// and in any case after the declaration of the key it uses.
func placeZone(g *model.Global, z *model.Zone, keyName string) {
	last := func(f func(model.GlobalItem) bool) int {
		at := -1
		for i, it := range g.Body {
			if f(it) {
				at = i
			}
		}
		return at
	}
	at := last(func(it model.GlobalItem) bool { _, ok := it.(*model.Zone); return ok })
	if at < 0 {
		at = last(func(it model.GlobalItem) bool { _, ok := it.(*model.Key); return ok })
	}
	if at < 0 {
		at = last(isSetting)
	}
	at++
	if keyName != "" {
		if kh := keyHolder(g, keyID(keyName)); kh >= at {
			at = kh + 1
		}
	}
	g.Body = slices.Insert(g.Body, at, model.GlobalItem(z))
}

// keyPost is the edit of POST /v1/keys, with the new key's name.
func keyPost(body []byte) (func(*model.Model) error, draft.ChangeDesc, string, error) {
	var req keyRequest
	if err := decodeStrict(body, &req); err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	id, err := createID(req.ID, model.KindKey)
	if err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	errs := declRequestErrs(nil, nil, req.Parent, req.Comments, false)
	for _, r := range []struct {
		name string
		nil  bool
	}{{"name", req.Name == nil}, {"algorithm", req.Algorithm == nil}, {"secret", req.Secret == nil}} {
		if r.nil {
			errs = append(errs, required(r.name))
		}
	}
	if req.Name != nil {
		errs = append(errs, keyNameErr("name", *req.Name)...)
	}
	errs = append(errs, keyFieldErrs(req)...)
	if len(errs) > 0 {
		return nil, draft.ChangeDesc{}, "", errs
	}
	it, err := parseDecl("key \""+*req.Name+"\" {\n\talgorithm "+*req.Algorithm+";\n\tsecret "+*req.Secret+";\n}\n", "key")
	if err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	k := it.(*model.Key)
	if k.Name != *req.Name {
		return nil, draft.ChangeDesc{}, "", validate.Errors{invalidValue("name", "name is not a key name")}
	}
	desc := draft.ChangeDesc{Method: http.MethodPost, Path: "/v1/keys", Summary: "add key " + id}
	return func(m *model.Model) error {
		if model.IDTaken(m, id) {
			return idTaken()
		}
		if len(findDecls(m, true, keyID(k.Name))) > 0 {
			return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "name", Code: "exists", Message: "a key with this name is already declared"}}}
		}
		c := *k
		c.ID = id
		c.Body = slices.Clone(k.Body)
		placeKey(m.Global, &c)
		return nil
	}, desc, id, nil
}

// editKeyPatch is the edit of PATCH /v1/keys/{id}: the algorithm and the
// secret given are set; a secret not given is kept. A name given renames the
// key, and every zone key and omapi-key statement naming it follows.
func editKeyPatch(id string, body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	var req keyRequest
	if err := decodeStrict(body, &req); err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	errs := append(declRequestErrs(req.ID, nil, req.Parent, req.Comments, true), keyFieldErrs(req)...)
	if req.Name != nil {
		errs = append(errs, keyNameErr("name", *req.Name)...)
	}
	if len(errs) > 0 {
		return nil, draft.ChangeDesc{}, errs
	}
	if req.Name != nil {
		it, err := parseDecl("key \""+*req.Name+"\" {\n\talgorithm hmac-sha256;\n\tsecret AAAA;\n}\n", "key")
		if err != nil {
			return nil, draft.ChangeDesc{}, err
		}
		if it.(*model.Key).Name != *req.Name {
			return nil, draft.ChangeDesc{}, validate.Errors{invalidValue("name", "name is not a key name")}
		}
	}
	algP, secP, err := keyParams(deref(req.Algorithm), deref(req.Secret))
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	desc := draft.ChangeDesc{Method: http.MethodPatch, Path: keyPath(id), Summary: "edit key " + id}
	if req.Name != nil {
		desc.Summary = "rename key " + id + " to " + *req.Name
	}
	return func(m *model.Model) error {
		d, err := findKeyByID(m, id)
		if err != nil {
			return err
		}
		k := d.it.(*model.Key)
		if req.Name != nil && *req.Name != k.Name {
			for _, o := range findDecls(m, true, keyID(*req.Name)) {
				if o.it != d.it {
					return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "name", Code: "exists", Message: "a key with this name is already declared"}}}
				}
			}
			renameKeyRefs(m, keyID(k.Name), *req.Name)
			k.Name = *req.Name
		}
		if req.Algorithm != nil {
			k.Body = setParam(k.Body, "algorithm", &model.Param{Name: "algorithm", Args: algP.Args})
		}
		if req.Secret != nil {
			k.Body = setParam(k.Body, "secret", &model.Param{Name: "secret", Args: secP.Args})
		}
		return nil
	}, desc, nil
}

// editKeyDelete is the edit of DELETE /v1/keys/{id}: a key a zone or an
// omapi-key statement still uses is a 409 naming them (D7; a batch deleting
// them first succeeds).
func editKeyDelete(id string) (func(*model.Model) error, draft.ChangeDesc) {
	desc := draft.ChangeDesc{Method: http.MethodDelete, Path: keyPath(id), Summary: "delete key " + id}
	return func(m *model.Model) error {
		d, err := findKeyByID(m, id)
		if err != nil {
			return err
		}
		name := d.it.(*model.Key).Name
		var errs validate.Errors
		if users := zoneUsers(m, keyID(name)); len(users) > 0 {
			errs = append(errs, validate.FieldError{Path: "zones", Code: "in_use", Message: "zones still use the key: " + listNames(users)})
		}
		if users := omapiKeyUsers(m, keyID(name)); len(users) > 0 {
			errs = append(errs, validate.FieldError{Path: "statements", Code: "in_use", Message: "omapi-key statements still use the key: " + listNames(users)})
		}
		if len(errs) > 0 {
			return &draft.Refusal{Status: http.StatusConflict, Errors: errs}
		}
		removeAt(d.body, d.index)
		return nil
	}, desc
}

// zoneKeyRef is the key id of a zone request: "" for null (remove), with
// set false when key is absent. A key that is not a string is a 400
// invalid_body; one that is not a key id, a 400 invalid_id or wrong_kind.
func zoneKeyRef(raw json.RawMessage) (id string, set bool, err error) {
	if raw == nil {
		return "", false, nil
	}
	if string(raw) == "null" {
		return "", true, nil
	}
	if json.Unmarshal(raw, &id) != nil {
		return "", false, badBody("key")
	}
	if err := checkID("key", id, model.KindKey); err != nil {
		return "", false, err
	}
	return id, true, nil
}

// zoneKeyParam is the key statement of a zone using the key named name.
func zoneKeyParam(name string) (*model.Param, error) {
	it, err := parseDecl(zoneText("z.example.", []string{"127.0.0.1"}, nil, name), "zone")
	if err != nil {
		return nil, err
	}
	_, p := param(it.(*model.Zone).Body, "key")
	return &model.Param{Name: "key", Args: p.Args}, nil
}

// unknownKey is the 422 of a zone naming a key id no key has.
func unknownKey() error {
	return &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: validate.Errors{{Path: "key", Code: "unknown_key", Message: "no key has this id"}}}
}

// zoneKeyName is the name of the key with the given id in m, a 422
// unknown_key when no key has it.
func zoneKeyName(m *model.Model, id string) (string, error) {
	d, err := findKeyByID(m, id)
	if err != nil {
		return "", unknownKey()
	}
	return d.it.(*model.Key).Name, nil
}

// zoneText is the declaration of zone name with the servers and key given.
func zoneText(name string, primary, secondary []string, key string) string {
	var b strings.Builder
	b.WriteString("zone " + name + " {\n")
	for _, l := range []struct {
		kw   string
		list []string
	}{{"primary", primary}, {"secondary", secondary}} {
		if len(l.list) > 0 {
			b.WriteString("\t" + l.kw + " " + strings.Join(l.list, ", ") + ";\n")
		}
	}
	if key != "" {
		b.WriteString("\tkey \"" + key + "\";\n")
	}
	b.WriteString("}\n")
	return b.String()
}

// noServer refuses a zone write that leaves z with neither a primary nor a
// secondary (D8). dhcpd -t accepts such a zone, but it gives dhcpd no
// server to send updates to.
func noServer(z *model.Zone) error {
	for _, kw := range []string{"primary", "secondary"} {
		if _, p := param(z.Body, kw); p != nil {
			return nil
		}
	}
	return &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: validate.Errors{{Path: "primary", Code: codeZoneNoServer,
		Message: "a zone needs a primary or a secondary server"}}}
}

// zoneFieldErrs checks the servers of a zone request.
func zoneFieldErrs(req zoneRequest) validate.Errors {
	var errs validate.Errors
	for _, l := range []struct {
		path string
		list *[]string
	}{{"primary", req.Primary}, {"secondary", req.Secondary}} {
		if l.list != nil {
			for i, s := range *l.list {
				errs = append(errs, wordErr(l.path+"["+strconv.Itoa(i)+"]", s, true)...)
			}
		}
	}
	return errs
}

// zonePost is the edit of POST /v1/zones, with the new zone's id. A key id
// no key has is a 422 unknown_key; a key that is not declared before the
// zone is refused by L3 (S-ref-key); a zone without a server is a 422 (D8).
func zonePost(body []byte) (func(*model.Model) error, draft.ChangeDesc, string, error) {
	var req zoneRequest
	if err := decodeStrict(body, &req); err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	id, err := createID(req.ID, model.KindZone)
	if err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	keyRef, _, err := zoneKeyRef(req.Key)
	if err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	errs := declRequestErrs(nil, nil, req.Parent, req.Comments, false)
	if req.Name == nil {
		errs = append(errs, required("name"))
	} else {
		errs = append(errs, wordErr("name", *req.Name, false)...)
	}
	errs = append(errs, zoneFieldErrs(req)...)
	if len(errs) > 0 {
		return nil, draft.ChangeDesc{}, "", errs
	}
	it, err := parseDecl(zoneText(*req.Name, deref2(req.Primary), deref2(req.Secondary), ""), "zone")
	if err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	z, ok := it.(*model.Zone)
	if !ok || z.Name != *req.Name {
		return nil, draft.ChangeDesc{}, "", validate.Errors{invalidValue("name", "name is not a zone name")}
	}
	desc := draft.ChangeDesc{Method: http.MethodPost, Path: "/v1/zones", Summary: "add zone " + id}
	return func(m *model.Model) error {
		if model.IDTaken(m, id) {
			return idTaken()
		}
		if len(findDecls(m, false, zoneID(z.Name))) > 0 {
			return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "name", Code: "exists", Message: "a zone with this name is already declared"}}}
		}
		c := *z
		c.ID = id
		c.Body = slices.Clone(z.Body)
		key := ""
		if keyRef != "" {
			name, err := zoneKeyName(m, keyRef)
			if err != nil {
				return err
			}
			p, err := zoneKeyParam(name)
			if err != nil {
				return err
			}
			c.Body = append(c.Body, model.ZoneItem(p))
			key = name
		}
		if err := noServer(&c); err != nil {
			return err
		}
		placeZone(m.Global, &c, key)
		return nil
	}, desc, id, nil
}

// editZonePatch is the edit of PATCH /v1/zones/{id}: the server lists and
// key given are set (an empty list or a null key removes the statement). A
// zone left without a server is a 422 (D8); a key id no key has, a 422
// unknown_key.
func editZonePatch(id string, body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	var req zoneRequest
	if err := decodeStrict(body, &req); err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	keyRef, setKey, err := zoneKeyRef(req.Key)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	errs := append(declRequestErrs(req.ID, req.Name, req.Parent, req.Comments, true), zoneFieldErrs(req)...)
	if len(errs) > 0 {
		return nil, draft.ChangeDesc{}, errs
	}
	it, err := parseDecl(zoneText("z.example.", deref2(req.Primary), deref2(req.Secondary), ""), "zone")
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	probe := it.(*model.Zone)
	desc := draft.ChangeDesc{Method: http.MethodPatch, Path: zonePath(id), Summary: "edit zone " + id}
	return func(m *model.Model) error {
		d, err := findDeclByID(m, false, id)
		if err != nil {
			return err
		}
		z := d.it.(*model.Zone)
		set := func(kw string, given bool) {
			if !given {
				return
			}
			_, p := param(probe.Body, kw)
			if p != nil {
				p = &model.Param{Name: kw, Args: p.Args}
			}
			z.Body = setParam(z.Body, kw, p)
		}
		set("primary", req.Primary != nil)
		set("secondary", req.Secondary != nil)
		if setKey {
			var p *model.Param
			if keyRef != "" {
				name, err := zoneKeyName(m, keyRef)
				if err != nil {
					return err
				}
				if p, err = zoneKeyParam(name); err != nil {
					return err
				}
			}
			z.Body = setParam(z.Body, "key", p)
		}
		return noServer(z)
	}, desc, nil
}

// editZoneDelete is the edit of DELETE /v1/zones/{id}.
func editZoneDelete(id string) (func(*model.Model) error, draft.ChangeDesc) {
	desc := draft.ChangeDesc{Method: http.MethodDelete, Path: zonePath(id), Summary: "delete zone " + id}
	return func(m *model.Model) error {
		d, err := findDeclByID(m, false, id)
		if err != nil {
			return err
		}
		removeAt(d.body, d.index)
		return nil
	}, desc
}

func deref2(l *[]string) []string {
	if l == nil {
		return nil
	}
	return *l
}

func (s *Server) handleKeyList(w http.ResponseWriter, r *http.Request) {
	s.declList(w, r, true)
}

func (s *Server) handleZoneList(w http.ResponseWriter, r *http.Request) {
	s.declList(w, r, false)
}

// declList answers the key (key set) or zone list, in model order.
func (s *Server) declList(w http.ResponseWriter, r *http.Request, key bool) {
	pg, ok := s.parsePageOrFail(w, r)
	if !ok {
		return
	}
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	list := []map[string]any{}
	for _, d := range findDecls(m, key, "") {
		if key {
			list = append(list, keyView(d))
		} else {
			list = append(list, zoneView(d, m))
		}
	}
	list = filterByName(r, list, "name")
	list, page := pageNamed(r, pg, list, "name", "name")
	w.Header().Set("ETag", tag)
	field := "zones"
	if key {
		field = "keys"
	}
	writeJSON(w, http.StatusOK, map[string]any{field: list, "page": page})
}

func (s *Server) handleKeyGet(w http.ResponseWriter, r *http.Request) {
	s.declGet(w, r, true)
}

func (s *Server) handleZoneGet(w http.ResponseWriter, r *http.Request) {
	s.declGet(w, r, false)
}

// declGet answers one key (key set) or zone.
func (s *Server) declGet(w http.ResponseWriter, r *http.Request, key bool) {
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	d, err := findDeclByID(m, key, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var v map[string]any
	if key {
		v = keyView(d)
	} else {
		v = zoneView(d, m)
	}
	s.withLastChange(r.Context(), v, r.PathValue("id"))
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, v)
}
