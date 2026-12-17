package database

import (
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// QueueOrder describes fixed SQL from the owner, never request input.
// Key is the unique primary key. Optional Position sorts before Key.
type QueueOrder[K int64 | string, P time.Time | int64] struct {
	Key        string
	Position   string
	NullsFirst bool
}

// LockFirstQueued keeps the owner's projection and returns false on an empty queue.
func LockFirstQueued[T any, K int64 | string, P time.Time | int64](query *gorm.DB, order QueueOrder[K, P], dest *T) (bool, error) {
	rows, err := LockQueueRows[T](query.Model(new(T)), order, 1)
	if err != nil || len(rows) == 0 {
		return false, err
	}
	*dest = rows[0]
	return true, nil
}

// LockQueueRows locks at most limit eligible rows in the caller's transaction.
// Supply a single-table model with predicates, without order or limit.
func LockQueueRows[T any, K int64 | string, P time.Time | int64](query *gorm.DB, order QueueOrder[K, P], limit int) ([]T, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("batch lock requires a positive limit")
	}
	if _, ok := query.Statement.ConnPool.(gorm.TxCommitter); !ok {
		return nil, gorm.ErrInvalidTransaction
	}
	lock := clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}
	sort := order.Key + " ASC"
	if order.Position != "" {
		sort = order.Position + " ASC, " + sort
		if order.NullsFirst {
			sort = order.Position + " IS NOT NULL, " + sort
		}
	}
	var items []T
	if !IsOceanBase(query) {
		err := query.Order(sort).Limit(limit).Clauses(lock).Find(&items).Error
		return items, err
	}

	// OceanBase applies LIMIT before skipping locked rows. Page only the
	// keys, then recheck eligibility under lock without LIMIT or OFFSET.
	type cursor struct {
		QueueKey      K
		QueuePosition *P
	}
	projection := order.Key + " AS queue_key"
	if order.Position != "" {
		projection += ", " + order.Position + " AS queue_position"
	}
	const pageSize = 32
	var after *cursor
	for {
		page := query.Session(&gorm.Session{})
		if after != nil {
			switch {
			case order.Position == "":
				page = page.Where(order.Key+" > ?", after.QueueKey)
			case after.QueuePosition == nil:
				page = page.Where("("+order.Position+" IS NOT NULL OR "+order.Key+" > ?)", after.QueueKey)
			default:
				page = page.Where("("+order.Position+", "+order.Key+") > (?, ?)", *after.QueuePosition, after.QueueKey)
			}
		}
		var keys []cursor
		if err := page.Select(projection).Order(sort).Limit(pageSize).Find(&keys).Error; err != nil {
			return nil, err
		}
		if len(keys) == 0 {
			return items, nil
		}
		lastPage := len(keys) < pageSize
		after = &keys[len(keys)-1]
		for len(keys) > 0 {
			count := min(limit-len(items), len(keys))
			ids := make([]K, count)
			for i, key := range keys[:count] {
				ids[i] = key.QueueKey
			}
			var locked []T
			q := query.Session(&gorm.Session{}).Where(order.Key+" IN ?", ids).Order(sort).Clauses(lock)
			if err := q.Find(&locked).Error; err != nil {
				return nil, err
			}
			items = append(items, locked...)
			if len(items) == limit {
				return items, nil
			}
			keys = keys[count:]
		}
		if lastPage {
			return items, nil
		}
	}
}
