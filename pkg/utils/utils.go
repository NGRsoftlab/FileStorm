package utils

import "regexp"

// ValidateFileName проверяет корректность имени файла
func ValidateFileName(filename string) bool {
	match, _ := regexp.MatchString(`^[a-zA-Z0-9_\-]+\.[a-zA-Z0-9]+$`, filename)
	return match
}
