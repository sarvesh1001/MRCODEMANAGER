package companies

// RoleTemplate defines a built-in role every company receives at onboarding.
type RoleTemplate struct {
	Name        string
	Level       int
	Description string
	Permissions []string
}

// DefaultRoles returns the 6 built-in roles created for every company.
// Permission names MUST match rows in permissions.permission_name.
// Unknown names are silently dropped by GrantRolePermissions — a typo
// surfaces as a role with fewer permissions, never an error.
func DefaultRoles() []RoleTemplate {
	return []RoleTemplate{
		{
			Name:        "owner",
			Level:       0,
			Description: "Full company access — cannot be removed",
			Permissions: []string{
				"store.item.view", "store.item.create", "store.item.update", "store.item.delete",
				"store.category.view", "store.category.manage",
				"store.godown.view", "store.godown.manage",
				"store.department.view", "store.department.manage",
				"store.issue.create", "store.issue.view_own", "store.issue.view_all", "store.issue.approve",
				"store.receive.create", "store.return.create",
				"store.adjustment.create", "store.adjustment.approve",
				"store.count.create", "store.count.view_own", "store.count.approve",
				"store.output.create", "store.output.view",
				"store.consumption.view_own", "store.consumption.view_all",
				"store.report.leak", "store.report.consumption_per_unit",
				"store.report.deadstock", "store.report.export",
				"store.reorder.view", "store.reorder.manage",
				"store.vendor.view", "store.vendor.manage",
				"store.user.view", "store.user.manage",
				"store.device.view", "store.device.revoke",
				"store.settings.view", "store.settings.manage",
				"store.bom.view", "store.bom.manage", "store.production.manage", "store.production.resolve",
			},
		},
		{
			Name:        "admin",
			Level:       100,
			Description: "Runs the factory — everything except owner-only levers",
			Permissions: []string{
				"store.item.view", "store.item.create", "store.item.update", "store.item.delete",
				"store.category.view", "store.category.manage",
				"store.godown.view", "store.godown.manage",
				"store.department.view", "store.department.manage",
				"store.issue.create", "store.issue.view_own", "store.issue.view_all", "store.issue.approve",
				"store.receive.create", "store.return.create",
				"store.adjustment.create", "store.adjustment.approve",
				"store.count.create", "store.count.view_own", "store.count.approve",
				"store.output.create", "store.output.view",
				"store.consumption.view_own", "store.consumption.view_all",
				"store.report.leak", "store.report.consumption_per_unit",
				"store.report.deadstock", "store.report.export",
				"store.reorder.view", "store.reorder.manage",
				"store.vendor.view", "store.vendor.manage",
				"store.user.view", "store.user.manage",
				"store.device.view",
				"store.settings.view",
				"store.bom.view", "store.bom.manage", "store.production.manage",
			},
		},
		{
			Name:        "supervisor",
			Level:       500,
			Description: "Approves issues, adjustments, stock takes — enters production output",
			Permissions: []string{
				"store.issue.view_all", "store.issue.approve",
				"store.adjustment.approve",
				"store.count.approve",
				"store.output.create", "store.output.view",
				"store.consumption.view_all",
				"store.report.leak",
				"store.reorder.view",
				"store.item.view", "store.category.view",
				"store.godown.view", "store.department.view",
				"store.bom.view", "store.bom.manage", "store.production.manage",
			},
		},
		{
			Name:        "purchase_manager",
			Level:       500,
			Description: "Manages vendors, reorder points, and purchases",
			Permissions: []string{
				"store.reorder.view", "store.reorder.manage",
				"store.vendor.view", "store.vendor.manage",
				"store.item.view", "store.item.update",
				"store.report.export",
			},
		},
		{
			Name:        "storekeeper",
			Level:       900,
			Description: "Day-to-day store operations — issue, receive, return, view lines & ledger",
			Permissions: []string{
				"store.issue.create", "store.issue.view_own", "store.issue.view_all",
				"store.receive.create", "store.return.create",
				"store.count.create", "store.count.view_own",
				"store.item.view", "store.category.view",
				"store.godown.view", "store.department.view",
				"store.bom.view", "store.production.manage",
			},
		},
		{
			Name:        "person",
			Level:       950,
			Description: "Worker / Thekedar — receives stock and views own issued items & alerts",
			Permissions: []string{
				"store.issue.view_own",
				"store.consumption.view_own",
				"store.item.view",
				"store.godown.view",
			},
		},
	}
}