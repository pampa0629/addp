package authorization

// Source access actions are resource rules, not function Permissions. Content
// reading includes metadata only while that content Grant is currently usable.
const (
	SourceAccessCreate       = "create"
	SourceAccessRead         = "read"
	SourceAccessMetadataRead = "metadata_read"
)

// ValidSourceAccessAction is restricted to read and Catalog fulfillment.
// Only direct grants to an NFS directory can authorize creation.
func ValidSourceAccessAction(action string) bool {
	return action == SourceAccessRead || action == SourceAccessMetadataRead
}
