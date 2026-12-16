package api

import (
	"encoding/json"
	"strings"
	"testing"
)

func jsonKeys(t *testing.T, v any) map[string]bool {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	for key := range fields {
		keys[key] = true
	}
	return keys
}

// A setting nobody classified is one whose secret leaks into the audit log the day it is added.
func TestEverySettingDefinitionChoosesWhetherItIsSecret(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, def := range settingDefs {
		if seen[def.key] {
			t.Errorf("setting %s is defined twice", def.key)
		}
		seen[def.key] = true
		if def.visibility != settingPlain && def.visibility != settingSecret {
			t.Errorf("setting %s does not say whether it is secret", def.key)
		}
		isNamedLikeASecret := strings.Contains(def.key, "secret") || strings.Contains(def.key, "password") || strings.Contains(def.key, "token")
		if isNamedLikeASecret && def.visibility != settingSecret {
			t.Errorf("setting %s looks like a secret but the audit log would keep its value", def.key)
		}
	}
	for _, field := range scalarSettings {
		if !seen[field.settingKey()] {
			t.Errorf("setting %s is read and stored but has no definition", field.settingKey())
		}
	}
}

// The response and the request have a field for every defined setting, named like its key; a
// secret is only reported as "<key>_set".
func TestSettingDefinitionsMatchTheFieldsOfTheSettingsAPI(t *testing.T) {
	t.Parallel()
	response := jsonKeys(t, serverSettings{})
	request := jsonKeys(t, settingsPatch{})
	for _, def := range settingDefs {
		if !request[def.key] {
			t.Errorf("PATCH has no field %s", def.key)
		}
		switch def.visibility {
		case settingPlain:
			if !response[def.key] {
				t.Errorf("GET has no field %s", def.key)
			}
		case settingSecret:
			if response[def.key] || !response[def.key+"_set"] {
				t.Errorf("GET must hide %s and tell with %s_set whether it is stored", def.key, def.key)
			}
		}
	}
}
