// Package common provides small shared helper utilities.
package common

// ValueOrDefault returns value, or defaultValue when value is the zero value (empty string or nil).
func ValueOrDefault[T any](value, defaultValue T) T {
	switch v := any(value).(type) {
	case string:
		if v == "" {
			return defaultValue
		}
		return value
	default:
		if any(value) == nil {
			return defaultValue
		}
		return value
	}
}
