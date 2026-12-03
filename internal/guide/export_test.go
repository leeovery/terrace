package guide

// SetupSource and Reference are the setup guide and terrace.hcl's
// reference as the binary embeds them, apart.
var (
	SetupSource = setupText
	Reference   = configText
)

// Demoted and Linked are demoted and linked, for their tests.
var (
	Demoted = demoted
	Linked  = linked
)
