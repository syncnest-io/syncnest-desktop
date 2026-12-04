package db

import (
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// HasRecrods reports whether the requested page contains records.
// Deprecated: use HasRecords. This spelling is kept for compatibility with codeflow.
func HasRecrods(total int64, page int64, pageSize int64) bool {
	return HasRecords(total, page, pageSize)
}

// HasRecords reports whether the requested page contains records.
func HasRecords(total int64, page int64, pageSize int64) bool {
	if total == 0 {
		return false
	}
	if pageSize > 0 && page > 0 {
		return total > (page-1)*pageSize
	}
	return true
}

// EscapeField quotes a field name to avoid conflicts with SQL keywords.
func EscapeField(field string) string {
	if strings.Contains(field, "(") {
		return field
	} else if strings.Contains(field, "->") {
		return field
	} else if arr := strings.Split(field, "."); len(arr) == 2 {
		return fmt.Sprintf("%s.`%s`", arr[0], arr[1])
	} else {
		return fmt.Sprintf("`%s`", field)
	}
}

func IsRecordNotFound(err error) bool {
	return errors.Is(err, gorm.ErrRecordNotFound)
}

func IsDBError(err error) bool {
	return err != nil && !errors.Is(err, gorm.ErrRecordNotFound)
}

// IsDbError is kept for compatibility with codeflow.
// Deprecated: use IsDBError.
func IsDbError(err error) bool {
	return IsDBError(err)
}
