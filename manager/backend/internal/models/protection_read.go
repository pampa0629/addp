package models

import "github.com/addp/common/dataprotection/projectionstore"

type ProtectionRead projectionstore.ProtectionRead

func (ProtectionRead) TableName() string { return "manager.protection_reads" }
