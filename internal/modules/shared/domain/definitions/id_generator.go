package definitions

// IDGenerator generates unique identifiers for requests and internal work.
type IDGenerator interface {
	GenerateID() string
}
