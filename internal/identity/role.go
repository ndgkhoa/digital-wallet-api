package identity

type Role string

const (
	RoleCustomer Role = "customer"
	RoleSupport  Role = "support"
	RoleOperator Role = "operator"
	RoleAdmin    Role = "admin"
)

func (r Role) Valid() bool {
	switch r {
	case RoleCustomer, RoleSupport, RoleOperator, RoleAdmin:
		return true
	}
	return false
}
