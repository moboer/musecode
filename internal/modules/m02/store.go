package m02

// Store is the durable persistence behind the IAM Service (AD-03a).
// The Service keeps its working set in memory (loaded once via Load) and
// writes every mutation through to the Store, so PostgreSQL is the
// durable record and a restart loses nothing except sessions — sessions
// are in-process by AD-04(a) and are deliberately NOT part of this
// interface. A nil Store means memory-only operation (phase-1 default,
// used by all unit tests).
type Store interface {
	SaveTenant(t Tenant) error
	SaveOrg(o Org) error
	DeleteOrg(id string) error
	SaveUser(u User) error
	SaveAction(action string) error
	SaveRecord(r Record) error
	LoadAll() (tenants []Tenant, orgs []Org, users []User, actions []string, records []Record, err error)
}
