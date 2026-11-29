package implementations

import (
	"sync"

	"github.com/PChaparro/serpentarius/internal/modules/shared/domain/definitions"
	"github.com/rs/xid"
)

// XIDGenerator implements IDGenerator with XID identifiers.
type XIDGenerator struct{}

var (
	xidGenerator     *XIDGenerator
	xidGeneratorOnce sync.Once
)

// GetXIDGenerator returns the shared XID generator.
func GetXIDGenerator() definitions.IDGenerator {
	xidGeneratorOnce.Do(func() {
		xidGenerator = &XIDGenerator{}
	})

	return xidGenerator
}

// GenerateID returns a new random XID.
func (g *XIDGenerator) GenerateID() string {
	return xid.New().String()
}
