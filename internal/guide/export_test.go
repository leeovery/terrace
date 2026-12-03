package guide

// SetupSource and Reference are the setup guide and terrace.hcl's
// reference as the binary embeds them, apart.
var (
	SetupSource = setupText
	Reference   = configText
)

// Demoted is demoted, for its tests.
var Demoted = demoted
