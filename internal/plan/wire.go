package plan

import "encoding/json/jsontext"

// The plan's JSON as `tofu show -json` writes it, holding only the parts the
// masked copy keeps: what isn't here is dropped from it. Values are kept as
// their raw JSON, so a number keeps its every digit.

type wirePlan struct {
	FormatVersion      string                 `json:"format_version"`
	TerraformVersion   string                 `json:"terraform_version,omitzero"`
	PlannedValues      *wireValues            `json:"planned_values,omitzero"`
	ResourceDrift      []wireResourceChange   `json:"resource_drift,omitzero"`
	ResourceChanges    []wireResourceChange   `json:"resource_changes,omitzero"`
	OutputChanges      map[string]*wireChange `json:"output_changes,omitzero"`
	PriorState         *wireState             `json:"prior_state,omitzero"`
	RelevantAttributes jsontext.Value         `json:"relevant_attributes,omitzero"`
	Timestamp          jsontext.Value         `json:"timestamp,omitzero"`
	Applyable          jsontext.Value         `json:"applyable,omitzero"`
	Complete           jsontext.Value         `json:"complete,omitzero"`
	Errored            jsontext.Value         `json:"errored,omitzero"`
}

type wireState struct {
	FormatVersion    string      `json:"format_version,omitzero"`
	TerraformVersion string      `json:"terraform_version,omitzero"`
	Values           *wireValues `json:"values,omitzero"`
}

type wireValues struct {
	Outputs    map[string]*wireOutput `json:"outputs,omitzero"`
	RootModule *wireModule            `json:"root_module,omitzero"`
}

type wireOutput struct {
	Sensitive bool           `json:"sensitive"`
	Type      jsontext.Value `json:"type,omitzero"`
	Value     jsontext.Value `json:"value,omitzero"`
}

type wireModule struct {
	Address      string         `json:"address,omitzero"`
	Resources    []wireResource `json:"resources,omitzero"`
	ChildModules []wireModule   `json:"child_modules,omitzero"`
}

type wireResource struct {
	Address         string         `json:"address"`
	Mode            string         `json:"mode,omitzero"`
	Type            string         `json:"type,omitzero"`
	Name            string         `json:"name,omitzero"`
	Index           jsontext.Value `json:"index,omitzero"`
	ProviderName    string         `json:"provider_name,omitzero"`
	SchemaVersion   jsontext.Value `json:"schema_version,omitzero"`
	DeposedKey      string         `json:"deposed_key,omitzero"`
	Tainted         jsontext.Value `json:"tainted,omitzero"`
	DependsOn       []string       `json:"depends_on,omitzero"`
	Values          jsontext.Value `json:"values,omitzero"`
	SensitiveValues jsontext.Value `json:"sensitive_values,omitzero"`
}

type wireResourceChange struct {
	Address         string         `json:"address"`
	PreviousAddress string         `json:"previous_address,omitzero"`
	ModuleAddress   string         `json:"module_address,omitzero"`
	Mode            string         `json:"mode,omitzero"`
	Type            string         `json:"type,omitzero"`
	Name            string         `json:"name,omitzero"`
	Index           jsontext.Value `json:"index,omitzero"`
	Deposed         string         `json:"deposed,omitzero"`
	ProviderName    string         `json:"provider_name,omitzero"`
	Change          wireChange     `json:"change"`
	ActionReason    string         `json:"action_reason,omitzero"`
}

type wireChange struct {
	Actions         []string       `json:"actions"`
	Before          jsontext.Value `json:"before,omitzero"`
	After           jsontext.Value `json:"after,omitzero"`
	AfterUnknown    jsontext.Value `json:"after_unknown,omitzero"`
	BeforeSensitive jsontext.Value `json:"before_sensitive,omitzero"`
	AfterSensitive  jsontext.Value `json:"after_sensitive,omitzero"`
	ReplacePaths    jsontext.Value `json:"replace_paths,omitzero"`
	Importing       *wireImporting `json:"importing,omitzero"`
}

type wireImporting struct {
	ID jsontext.Value `json:"id,omitzero"`
}

// The values of a resource change's mode and actions.
const (
	modeData = "data"

	actionNoOp   = "no-op"
	actionCreate = "create"
	actionRead   = "read"
	actionUpdate = "update"
	actionDelete = "delete"
	actionForget = "forget"
)
