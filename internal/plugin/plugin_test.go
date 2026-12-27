package plugin

import "testing"

func TestPermissionAllowsOnlyTheIntendedActors(t *testing.T) {
	member := Actor{ID: "m", Role: RoleMember}
	admin := Actor{ID: "a", Role: RoleAdmin}
	owner := Actor{ID: "o", Role: RoleOwner}
	unknown := Actor{ID: "u", Role: RoleNone}
	root := Actor{ID: "r", Role: RoleMember, SuperUser: true}
	private := Actor{ID: "p", Role: RoleNone}

	tests := []struct {
		name  string
		perm  Permission
		kind  WorkspaceKind
		actor Actor
		want  bool
	}{
		{"everyone lets a group member through", Everyone, Group, member, true},
		{"workspace admin stops a group member", WorkspaceAdmin, Group, member, false},
		{"workspace admin stops a group member without a known role", WorkspaceAdmin, Group, unknown, false},
		{"workspace admin lets a group admin through", WorkspaceAdmin, Group, admin, true},
		{"workspace admin lets a group owner through", WorkspaceAdmin, Group, owner, true},
		{"workspace admin lets the private chat user through", WorkspaceAdmin, Private, private, true},
		{"super user only stops a group owner", SuperUserOnly, Group, owner, false},
		{"super user only stops the private chat user", SuperUserOnly, Private, private, false},
		{"super user only lets a super user through", SuperUserOnly, Group, root, true},
		{"workspace admin lets a super user who is a plain member through", WorkspaceAdmin, Group, root, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.perm.Allows(tt.kind, tt.actor); got != tt.want {
				t.Fatalf("Allows = %v, want %v", got, tt.want)
			}
		})
	}
}
