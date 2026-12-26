package workspace

type permission int

const (
	permViewWorkspace permission = iota
	permViewMembers
	permViewRepositories
	permViewFilteredAudit
	permActiveWorkspace
	permViewFullAudit
	permUpdateSettings
	permManageRepositories
	permAddMembers
	permRemoveMembers
	permManageAdmins
	permChangeRoles
	permTransferOwnership
	permDeleteWorkspace
)

var rolePermissions = map[string]map[permission]bool{
	"member": {
		permViewWorkspace: true, permViewMembers: true, permViewRepositories: true, permViewFilteredAudit: true, permActiveWorkspace: true,
	},
	"admin": {
		permViewWorkspace: true, permViewMembers: true, permViewRepositories: true, permViewFilteredAudit: true, permActiveWorkspace: true,
		permViewFullAudit: true, permUpdateSettings: true, permManageRepositories: true, permAddMembers: true, permRemoveMembers: true,
	},
	"owner": {
		permViewWorkspace: true, permViewMembers: true, permViewRepositories: true, permViewFilteredAudit: true, permActiveWorkspace: true,
		permViewFullAudit: true, permUpdateSettings: true, permManageRepositories: true, permAddMembers: true, permRemoveMembers: true,
		permManageAdmins: true, permChangeRoles: true, permTransferOwnership: true, permDeleteWorkspace: true,
	},
}

func roleCan(role string, p permission) bool {
	permissions, ok := rolePermissions[role]
	return ok && permissions[p]
}
