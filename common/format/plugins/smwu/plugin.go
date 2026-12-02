package smwu

import (
	"github.com/addp/common/datatype"
	"github.com/addp/common/format"
)

type Plugin struct{}

func (p *Plugin) Format() format.FormatType {
	return format.FormatSMWU
}

func (p *Plugin) Descriptor() format.FormatDescriptor {
	return format.FormatDescriptor{
		ID:       "builtin-smwu",
		Format:   p.Format(),
		I18nKey:  "format.smwu",
		DataType: datatype.Document,
		Layouts:  []string{format.LayoutSingle},
		Identification: format.FormatIdentification{
			Extensions: []string{".smwu"},
		},
	}
}

func init() {
	if err := format.RegisterFormatPlugin(&Plugin{}); err != nil {
		panic(err)
	}
}
