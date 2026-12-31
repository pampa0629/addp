package format

// OfflineModel3DPreviewPolicy identifies an HTML artifact produced by the
// Model3D glb_to_html workflow operator. It is a format fact, not an access
// grant. Consumers must still verify the current source read and protection
// state before delivering the embedded model.
const OfflineModel3DPreviewPolicy = "offline_model3d/v1"
