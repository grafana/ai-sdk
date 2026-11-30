// Package jsonmerge combines decoded JSON objects without mutating the inputs.
package jsonmerge

import "maps"

// Objects merges the override into a new object. Only paired objects recurse;
// other values are reused as-is. Protected keys are skipped on the override
// side at each visited object, not inside values that replace a member.
func Objects(base, override map[string]any) map[string]any {
	result := make(map[string]any, len(base)+len(override))
	maps.Copy(result, base)
	for key, value := range override {
		if ProtectedKey(key) {
			continue
		}
		if object, ok := IfObjects(base[key], value); ok {
			value = object
		}
		result[key] = value
	}
	return result
}

// IfObjects merges the values only if both are decoded JSON objects.
func IfObjects(base, override any) (map[string]any, bool) {
	baseObject, baseOK := base.(map[string]any)
	overrideObject, overrideOK := override.(map[string]any)
	if !baseOK || !overrideOK {
		return nil, false
	}
	return Objects(baseObject, overrideObject), true
}

// ProtectedKey reports a key skipped when overlaying an object.
func ProtectedKey(key string) bool {
	return key == "__proto__" || key == "constructor" || key == "prototype"
}
