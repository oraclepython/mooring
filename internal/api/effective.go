package api

import (
	"bytes"
	"encoding/json"
)

// effectiveBody returns body as stored for replay: with "id": createdID
// added when createdID is not empty and body (a JSON object) has no "id"
// member; body unchanged otherwise. An empty body gives nil when createdID
// is empty, else {"id": createdID}.
func effectiveBody(body []byte, createdID string) (json.RawMessage, error) {
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		if createdID == "" {
			return nil, nil
		}
		body = []byte("{}")
	}
	if createdID == "" {
		return json.RawMessage(bytes.Clone(body)), nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil || m == nil {
		return json.RawMessage(bytes.Clone(body)), nil
	}
	if _, ok := m["id"]; ok {
		return json.RawMessage(bytes.Clone(body)), nil
	}
	id, err := json.Marshal(createdID)
	if err != nil {
		return nil, err
	}
	m["id"] = id
	out, err := json.Marshal(m)
	return out, err
}
