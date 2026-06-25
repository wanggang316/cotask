package httpapi

import (
	"encoding/json"
	"net/http"
	"unicode/utf8"

	"github.com/gump/cotask/server/internal/store"
)

func (a *API) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	s, err := a.store.GetSettings(r.Context(), userIDFrom(r.Context()))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s)
}

// handleUpdateSettings decodes into a presence map so nullable fields can be
// cleared (explicit null) versus left unchanged (key absent). Preferences are
// shallow-merged by the store.
func (a *API) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var raw map[string]json.RawMessage
	if err := decode(r, &raw); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}

	var patch store.SettingsPatch
	for key, msg := range raw {
		switch key {
		case "theme":
			var v string
			if err := json.Unmarshal(msg, &v); err != nil {
				writeErr(w, http.StatusBadRequest, "theme must be a string")
				return
			}
			if v != "light" && v != "dark" && v != "system" {
				writeErr(w, http.StatusBadRequest, "theme must be light, dark or system")
				return
			}
			patch.Theme = &v
		case "displayName":
			var v string
			if err := json.Unmarshal(msg, &v); err != nil {
				writeErr(w, http.StatusBadRequest, "displayName must be a string")
				return
			}
			patch.DisplayName = &v
		case "profileDescription":
			var v string
			if err := json.Unmarshal(msg, &v); err != nil {
				writeErr(w, http.StatusBadRequest, "profileDescription must be a string")
				return
			}
			if utf8.RuneCountInString(v) > 2000 {
				writeErr(w, http.StatusBadRequest, "profileDescription must be at most 2000 characters")
				return
			}
			patch.ProfileDescription = &v
		case "language":
			patch.Language = nullStrFromMsg(msg)
		case "timezone":
			patch.Timezone = nullStrFromMsg(msg)
		case "avatarUrl":
			patch.AvatarURL = nullStrFromMsg(msg)
		case "preferences":
			if string(msg) == "null" {
				continue
			}
			var v map[string]any
			if err := json.Unmarshal(msg, &v); err != nil {
				writeErr(w, http.StatusBadRequest, "preferences must be an object")
				return
			}
			if v == nil {
				v = map[string]any{}
			}
			patch.Preferences = v
		}
	}

	out, err := a.store.UpdateSettings(r.Context(), userIDFrom(r.Context()), patch)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// nullStrFromMsg maps a JSON value to a tri-state nullable string: null clears,
// a string sets, anything invalid is treated as absent.
func nullStrFromMsg(msg json.RawMessage) store.NullStr {
	if string(msg) == "null" {
		return store.NullStr{Present: true, Value: nil}
	}
	var v string
	if err := json.Unmarshal(msg, &v); err != nil {
		return store.NullStr{}
	}
	return store.NullStr{Present: true, Value: &v}
}
