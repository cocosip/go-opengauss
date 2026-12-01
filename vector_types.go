package opengauss

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"strconv"

	"github.com/cocosip/go-opengauss/internal/oid"
	"github.com/cocosip/go-opengauss/internal/proto"
)

// VectorTypes reports the type OIDs a server uses for the vector family. A zero
// field means the probe did not find that type, either because the extension is
// absent or because the name is not a vector type on this build.
//
// The OIDs are specific to a server build: 7.x declares the kernel types
// vector, halfvec and sparsevec, while a 6.x dataVec extension installs the
// same names with different OIDs. The driver names the 7.x OIDs without a
// probe; DetectVectorTypes resolves the others and lets
// ColumnTypeDatabaseTypeName report them too.
type VectorTypes struct {
	Vector    int32
	Halfvec   int32
	Sparsevec int32
}

// Available reports whether the probe found at least one vector type.
func (v VectorTypes) Available() bool {
	return v.Vector != 0 || v.Halfvec != 0 || v.Sparsevec != 0
}

// vectorTypeQuery reads the vector types together with their array types. The
// catalog is the authority on the OIDs, so the same query works on a 7.x kernel
// build and on a 6.x dataVec extension.
const vectorTypeQuery = `SELECT t.oid, t.typname, t.typelem
FROM pg_catalog.pg_type t
WHERE t.typname IN ('vector', 'halfvec', 'sparsevec')
   OR t.typelem IN (SELECT e.oid FROM pg_catalog.pg_type e
                    WHERE e.typname IN ('vector', 'halfvec', 'sparsevec'))
ORDER BY t.oid`

// DetectVectorTypes asks session for the OIDs of the vector family and caches
// the names on the physical connection, so ColumnTypeDatabaseTypeName reports a
// 6.x dataVec type whose OID this package does not hardcode. It is refused
// inside a transaction, where a failed probe would abort the caller's work.
//
// The cache belongs to one physical connection. Take the session with db.Conn
// and keep it for the queries whose vector columns need naming; a later
// db.Conn may return a different session and its type names start unknown.
func DetectVectorTypes(ctx context.Context, session *sql.Conn) (VectorTypes, error) {
	if session == nil {
		return VectorTypes{}, errors.New("opengauss: DetectVectorTypes needs a connection taken with db.Conn")
	}
	var types VectorTypes
	err := session.Raw(func(driverConn any) error {
		c, ok := driverConn.(*conn)
		if !ok {
			return fmt.Errorf("opengauss: DetectVectorTypes needs an openGauss connection, got %T", driverConn)
		}
		detected, err := c.detectVectorTypes(ctx)
		types = detected
		return err
	})
	if err != nil {
		return VectorTypes{}, err
	}
	return types, nil
}

// probeVectorTypesOnConnect runs the optional probe when vector_types=auto. A
// probe that fails without breaking the session is ignored: the type names stay
// unknown and the caller can retry with DetectVectorTypes. A probe that left the
// session unusable is returned so the connection attempt fails normally.
func (c *conn) probeVectorTypesOnConnect(ctx context.Context) error {
	if c.config.VectorTypes != VectorTypesAuto {
		return nil
	}
	_, err := c.detectVectorTypes(ctx)
	if err != nil && c.bad {
		return err
	}
	return nil
}

// discoveredType is one pg_type row from the vector probe.
type discoveredType struct {
	oid     int32
	name    string
	element int32
}

// detectVectorTypes reads the probe once per physical connection.
func (c *conn) detectVectorTypes(ctx context.Context) (VectorTypes, error) {
	if c.vectorTypesKnown {
		return c.vectorTypes, nil
	}
	if c.txnStatus != proto.TxnIdle {
		return VectorTypes{}, errors.New("opengauss: DetectVectorTypes cannot run inside a transaction")
	}
	rows, err := c.QueryContext(ctx, vectorTypeQuery, nil)
	if err != nil {
		return VectorTypes{}, err
	}
	var found []discoveredType
	dest := make([]driver.Value, 3)
	for {
		err := rows.Next(dest)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			_ = rows.Close()
			return VectorTypes{}, err
		}
		typeOID, ok := asOID(dest[0])
		if !ok {
			_ = rows.Close()
			return VectorTypes{}, fmt.Errorf("opengauss: the vector type probe returned a type OID of type %T", dest[0])
		}
		name, ok := dest[1].(string)
		if !ok {
			_ = rows.Close()
			return VectorTypes{}, fmt.Errorf("opengauss: the vector type probe returned a name of type %T", dest[1])
		}
		element, ok := asOID(dest[2])
		if !ok {
			_ = rows.Close()
			return VectorTypes{}, fmt.Errorf("opengauss: the vector type probe returned an element OID of type %T", dest[2])
		}
		found = append(found, discoveredType{oid: typeOID, name: name, element: element})
	}
	if err := rows.Close(); err != nil {
		return VectorTypes{}, err
	}
	types, names := assembleVectorTypes(found)
	c.vectorTypes = types
	c.vectorTypesKnown = true
	c.discoveredTypes = names
	return types, nil
}

// asOID reads an OID value. The decoders return int64 for the oid type; the
// string and []byte forms keep a server that reports the column as text usable.
func asOID(value driver.Value) (int32, bool) {
	switch v := value.(type) {
	case int64:
		return int32(v), true
	case []byte:
		return asOID(string(v))
	case string:
		oid, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return 0, false
		}
		return int32(oid), true
	}
	return 0, false
}

// assembleVectorTypes splits the probe's rows into the element types, the array
// types and the named OID map the result metadata uses.
func assembleVectorTypes(found []discoveredType) (VectorTypes, map[int32]string) {
	var types VectorTypes
	elements := make(map[int32]string, 3)
	for _, row := range found {
		if row.element != 0 {
			continue
		}
		elements[row.oid] = row.name
		switch row.name {
		case "vector":
			types.Vector = row.oid
		case "halfvec":
			types.Halfvec = row.oid
		case "sparsevec":
			types.Sparsevec = row.oid
		}
	}
	names := make(map[int32]string, len(found))
	for typeOID, name := range elements {
		names[typeOID] = name
	}
	for _, row := range found {
		if row.element == 0 {
			continue
		}
		if name, ok := elements[row.element]; ok {
			names[row.oid] = name + "[]"
		}
	}
	return types, names
}

// columnTypeName resolves a result column's type OID. A probed name wins; when
// the probe found no such vector type, the hardcoded 7.x name is suppressed so
// a build without the type is not misnamed.
func columnTypeName(c *conn, typeOID int32) string {
	if c != nil {
		if name, ok := c.discoveredTypes[typeOID]; ok {
			return name
		}
		if c.vectorTypesKnown && oid.IsVector(typeOID) {
			return ""
		}
	}
	return oid.TypeName(typeOID)
}
