// Package iceberg identifies tables loaded by an Iceberg REST catalog.
package iceberg

import (
	"github.com/addp/common/datatype"
	"github.com/addp/common/format"
)

type Plugin struct{}

func (Plugin) Format() format.FormatType { return format.FormatIceberg }

func (Plugin) Descriptor() format.FormatDescriptor {
	return format.FormatDescriptor{
		ID: "builtin-iceberg", Format: format.FormatIceberg, I18nKey: "format.iceberg",
		DataType: datatype.Table, Layouts: []string{format.LayoutSingle},
	}
}

func init() {
	if err := format.RegisterFormatPlugin(Plugin{}); err != nil {
		panic(err)
	}
}
