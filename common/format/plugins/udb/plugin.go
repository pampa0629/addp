package udb

import (
	"github.com/addp/common/datatype"
	"github.com/addp/common/format"
)

type Plugin struct{}

func (p *Plugin) Format() format.FormatType {
	return format.FormatUDB
}

func (p *Plugin) Descriptor() format.FormatDescriptor {
	return format.FormatDescriptor{
		ID:       "builtin-udb",
		Format:   p.Format(),
		I18nKey:  "format.udb",
		DataType: datatype.Container,
		Layouts:  []string{format.LayoutMulti},
		Identification: format.FormatIdentification{
			Extensions: []string{".udb"},
		},
	}
}

func (*Plugin) RelatedRefSpecs() []format.RelatedRefSpec {
	return []format.RelatedRefSpec{
		{Extension: ".udb", Role: "main", Required: true, Primary: true},
		{Extension: ".udd", Role: "attributes", Required: true},
	}
}

func init() {
	if err := format.RegisterFormatPlugin(&Plugin{}); err != nil {
		panic(err)
	}
}
