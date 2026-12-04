package kmz

import (
	"github.com/addp/common/datatype"
	"github.com/addp/common/format"
	"github.com/addp/common/format/plugins/gdalvector"
)

func init() {
	plugin := gdalvector.NewReadOnlyPlugin(format.FormatDescriptor{
		ID: "builtin-kmz", Format: format.FormatKMZ, I18nKey: "format.kmz",
		DataType: datatype.Container, Layouts: []string{format.LayoutSingle},
		Identification: format.FormatIdentification{
			Extensions: []string{".kmz"},
			MimeTypes:  []string{"application/vnd.google-earth.kmz"},
		},
	})
	if err := format.RegisterFormatPlugin(plugin); err != nil {
		panic(err)
	}
}
