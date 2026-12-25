package ui

// Title names the state of the page. Browsers keep titles in tabs and in a synchronized history, so it never
// contains text of the user or data of the vehicle.
func (v View) Title() string {
	title := v.state() + " · Packtrace"
	if v.Error != "" || v.Test != nil && len(v.Test.Problems) > 0 {
		return "Error: " + title
	}
	return title
}

// The pages of an account.
const (
	PageStart    = "start"
	PagePublic   = "public"
	PageSignIn   = "sign-in"
	PageAccount  = "account"
	PageCode     = "code"
	PageAccounts = "accounts"
	PageManage   = "manage"
	PageDelete   = "delete"
	PageReports  = "reports"
	PageUnowned  = "unowned"
	PageMove     = "move"
	PageAssign   = "assign-entries"
	PageRemove   = "delete-entries"
)

var pageTitles = map[string]string{PageStart: "Upload a recording",
	PagePublic: "Choose the vehicle profile", PageSignIn: "Sign in", PageAccount: "Account",
	PageCode: "Set a password with a code", PageAccounts: "Accounts",
	PageManage: "Manage an account", PageDelete: "Delete an account",
	PageReports: "All reports", PageUnowned: "Reports without an account",
	PageMove: "Assign entries", PageAssign: "Confirm the assignment", PageRemove: "Confirm the deletion"}

const whichVehicle = "Which vehicle is this?"

// state follows the order of the template.
func (v View) state() string {
	if title := pageTitles[v.Page]; title != "" {
		return title
	}
	switch {
	case v.Choose != nil:
		return whichVehicle
	case v.User.ID != "" && v.Suffix == "":
		return "My reports"
	}
	return v.vehicleState()
}

func (v View) vehicleState() string {
	switch {
	case v.Drop != nil && v.Drop.Suffix != "":
		return "Enter the vehicle password"
	case v.Drop != nil:
		return whichVehicle
	case v.Suffix == "":
		return "Open a vehicle"
	case v.Entry != nil && v.Latest:
		return "Recalculated preview"
	case v.Entry != nil:
		return "Saved report"
	case v.Review != nil && len(v.Review.Mappings) > 0:
		return "Choose the vehicle profile"
	case v.Review != nil:
		return "Check the archive"
	case v.Removal != nil:
		return v.Removal.state()
	case v.Test != nil:
		return v.Test.state()
	case v.Trend != nil:
		return "Battery over time"
	case v.Batch != nil:
		return "Import result"
	}
	return "Vehicle history"
}

func (r Removal) state() string {
	if r.Entry != nil {
		return "Delete report"
	}
	return "Remove vehicle"
}

func (p TestPage) state() string {
	switch {
	case p.Mode == TestDelete:
		return "Delete battery test"
	case p.Mode == TestForm && p.ID != "":
		return "Edit battery test"
	case p.Mode == TestForm:
		return "Enter a battery test"
	}
	return "Independent battery test"
}
