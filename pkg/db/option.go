package db

import (
	"fmt"
	"strings"

	"github.com/samber/lo"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	DefaultPageSize = 15
	MaxPageSize     = 10000
)

type Option func(db *gorm.DB) *gorm.DB

func WithFilter(filter any) Option {
	return func(db *gorm.DB) *gorm.DB {
		if filter == nil {
			return db
		}
		where, args, err := BuildQuery(filter)
		if err != nil {
			db.AddError(err)
			return db
		}
		if where != "" {
			db = db.Where(where, args...)
		}
		return db
	}
}

func WithField(fields string) Option {
	return func(db *gorm.DB) *gorm.DB {
		if fields != "" {
			return db.Select(fields)
		}
		return db
	}
}

func WithWhere(where string, args ...any) Option {
	return func(db *gorm.DB) *gorm.DB {
		if where != "" {
			return db.Where(where, args...)
		}
		return db
	}
}

func WithTable(table string) Option {
	return func(db *gorm.DB) *gorm.DB {
		if table != "" {
			return db.Table(table)
		}
		return db
	}
}

func WithRaw(query string, args ...any) Option {
	return func(db *gorm.DB) *gorm.DB {
		if strings.TrimSpace(query) == "" {
			return db
		}
		raw := db.Session(&gorm.Session{NewDB: true}).Raw(query, args...)
		return db.Table("(?) AS raw_query", raw)
	}
}

func WithJoin(join string, args ...any) Option {
	return func(db *gorm.DB) *gorm.DB {
		if join != "" {
			return db.Joins(join, args...)
		}
		return db
	}
}

func WithGroup(group string) Option {
	return func(db *gorm.DB) *gorm.DB {
		if group != "" {
			return db.Group(group)
		}
		return db
	}
}

func WithPaging(page, size int64) Option {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = DefaultPageSize
	} else if size > MaxPageSize {
		size = MaxPageSize
	}
	offset := (page - 1) * size
	return func(db *gorm.DB) *gorm.DB {
		return db.Offset(int(offset)).Limit(int(size))
	}
}

func WithOrder(order string, allowFields []string) Option {
	var orders []string
	for value := range strings.SplitSeq(order, ",") {
		if value = strings.TrimSpace(value); value != "" {
			direction := "ASC"
			switch value[0] {
			case '-':
				value = value[1:]
				direction = "DESC"
			case '+':
				value = value[1:]
			}
			if len(allowFields) == 0 || lo.Contains(allowFields, value) {
				orders = append(orders, fmt.Sprintf("%s %s", EscapeField(value), direction))
			}
		}
	}
	return func(db *gorm.DB) *gorm.DB {
		if len(orders) > 0 {
			return db.Order(strings.Join(orders, ","))
		}
		return db
	}
}

func WithClauses(conditions ...clause.Expression) Option {
	return func(db *gorm.DB) *gorm.DB {
		return db.Clauses(conditions...)
	}
}

func WithLimit(limit int64) Option {
	return func(db *gorm.DB) *gorm.DB {
		if limit > 0 {
			return db.Limit(int(limit))
		}
		return db
	}
}

func WithOffset(offset int64) Option {
	return func(db *gorm.DB) *gorm.DB {
		if offset > 0 {
			return db.Offset(int(offset))
		}
		return db
	}
}
