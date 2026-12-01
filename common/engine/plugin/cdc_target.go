package plugin

import "errors"

var ErrCDCTargetExists = errors.New("database CDC initial snapshot target table must not already exist")
