package wall

// Built-in reference kinds are suggestions with stable search keys, not a
// restriction on existing or custom types. A type describes a link; it never
// implies an access tag, monitored resource or repository identity.
type referenceType struct {
	Key   string
	Label string
}

var referenceTypes = []referenceType{
	{"reference", "General reference"},
	{"repository", "Repository"},
	{"issue", "Issue"},
	{"pull_request", "Pull request"},
	{"merge_request", "Merge request"},
	{"release", "Release"},
	{"workflow", "Workflow / CI"},
	{"job", "Job"},
	{"document", "Document"},
	{"spreadsheet", "Spreadsheet"},
	{"file", "File"},
	{"website", "Website"},
	{"discussion", "Discussion"},
	{"source", "Source"},
	{"documentation", "Documentation"},
	{"dependency", "Dependency"},
	{"related", "Related"},
	{"evidence", "Evidence"},
}

const customReferenceType = "__custom"

type referenceTypeFieldData struct {
	Options  []referenceType
	Selected string
	Custom   string
}

func referenceTypeField(value string) referenceTypeFieldData {
	if value == "" {
		value = "reference"
	}
	for _, option := range referenceTypes {
		if option.Key == value {
			return referenceTypeFieldData{Options: referenceTypes, Selected: value}
		}
	}
	return referenceTypeFieldData{Options: referenceTypes, Selected: customReferenceType, Custom: value}
}

func referenceTypeLabel(value string) string {
	for _, option := range referenceTypes {
		if option.Key == value {
			return option.Label
		}
	}
	return value
}
