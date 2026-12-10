package mongoexec

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/local/dbx-plugin-mongo-sql/internal/sqlmongo"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Document editing from the result grid. Documents are addressed by _id and exchanged as
// relaxed Extended JSON; edits keep the BSON type already stored (an Int64 stays Int64,
// a Date stays a Date) unless the new value is explicitly typed.

var errNotFound = errors.New("document not found: it may have been deleted or its _id changed")

// ParseExt reads one Extended JSON value (relaxed or canonical).
func ParseExt(text string) (any, error) {
	var d bson.D
	if err := bson.UnmarshalExtJSON([]byte(`{"v":`+text+`}`), false, &d); err != nil {
		return nil, fmt.Errorf("invalid JSON: %v", err)
	}
	return d[0].Value, nil
}

// ParseExtDoc reads an Extended JSON document.
func ParseExtDoc(text string) (bson.D, error) {
	var d bson.D
	if err := bson.UnmarshalExtJSON([]byte(text), false, &d); err != nil {
		return nil, fmt.Errorf("invalid JSON document: %v", err)
	}
	return d, nil
}

func (c *Conn) collection(db, name string) (*mongo.Collection, error) {
	if db == "" {
		db = c.Database
	}
	if db == "" || name == "" {
		return nil, fmt.Errorf("database and collection are required")
	}
	return c.Client.Database(db).Collection(name), nil
}

func extMap(raw bson.Raw) (map[string]any, error) {
	j, err := bson.MarshalExtJSON(raw, false, false)
	if err != nil {
		return nil, err
	}
	m := map[string]any{}
	return m, json.Unmarshal(j, &m)
}

// GetDoc returns the whole document as relaxed Extended JSON.
func (c *Conn) GetDoc(ctx context.Context, db, coll string, id any) (map[string]any, error) {
	col, err := c.collection(db, coll)
	if err != nil {
		return nil, err
	}
	raw, err := col.FindOne(ctx, bson.D{{Key: "_id", Value: id}}).Raw()
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	return extMap(raw)
}

// SetField sets one (dotted) field. With keepType the value is converted to the type of
// the value stored there now.
func (c *Conn) SetField(ctx context.Context, db, coll string, id any, path string, value any, keepType bool) (map[string]any, error) {
	if path == "" || path == "_id" {
		return nil, fmt.Errorf("_id cannot be edited; duplicate the document instead")
	}
	col, err := c.collection(db, coll)
	if err != nil {
		return nil, err
	}
	filter := bson.D{{Key: "_id", Value: id}}
	if keepType {
		raw, err := col.FindOne(ctx, filter, options.FindOne().SetProjection(bson.D{{Key: path, Value: 1}})).Raw()
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, errNotFound
		}
		if err != nil {
			return nil, err
		}
		if old, err := raw.LookupErr(strings.Split(path, ".")...); err == nil {
			if value, err = coerce(old, value); err != nil {
				return nil, fmt.Errorf("%s: %v", path, err)
			}
		}
	}
	r, err := col.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: path, Value: value}}}})
	if err != nil {
		return nil, err
	}
	if r.MatchedCount == 0 {
		return nil, errNotFound
	}
	return c.GetDoc(ctx, db, coll, id)
}

// ReplaceDoc replaces a document; numbers, dates and ids keep their stored types.
func (c *Conn) ReplaceDoc(ctx context.Context, db, coll string, id any, doc bson.D) (map[string]any, error) {
	col, err := c.collection(db, coll)
	if err != nil {
		return nil, err
	}
	filter := bson.D{{Key: "_id", Value: id}}
	var old bson.D
	if err := col.FindOne(ctx, filter).Decode(&old); errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errNotFound
	} else if err != nil {
		return nil, err
	}
	for _, e := range doc {
		if e.Key == "_id" && !sameID(e.Value, id) {
			return nil, fmt.Errorf("_id cannot be changed; duplicate the document instead")
		}
	}
	doc = preserve(old, doc).(bson.D)
	r, err := col.ReplaceOne(ctx, filter, doc)
	if err != nil {
		return nil, err
	}
	if r.MatchedCount == 0 {
		return nil, errNotFound
	}
	return c.GetDoc(ctx, db, coll, id)
}

func sameID(a, b any) bool {
	x, _ := bson.Marshal(bson.D{{Key: "v", Value: a}})
	y, _ := bson.Marshal(bson.D{{Key: "v", Value: b}})
	if string(x) == string(y) {
		return true
	}
	// 5 (int32) and 5 (int64) are the same _id to MongoDB.
	fa, oka := num(a)
	fb, okb := num(b)
	return oka && okb && fa == fb
}

// InsertDoc inserts a document and returns it with its generated _id.
func (c *Conn) InsertDoc(ctx context.Context, db, coll string, doc bson.D) (map[string]any, error) {
	col, err := c.collection(db, coll)
	if err != nil {
		return nil, err
	}
	r, err := col.InsertOne(ctx, doc)
	if err != nil {
		return nil, err
	}
	return c.GetDoc(ctx, db, coll, r.InsertedID)
}

// DeleteDoc deletes one document by _id.
func (c *Conn) DeleteDoc(ctx context.Context, db, coll string, id any) error {
	col, err := c.collection(db, coll)
	if err != nil {
		return err
	}
	r, err := col.DeleteOne(ctx, bson.D{{Key: "_id", Value: id}})
	if err != nil {
		return err
	}
	if r.DeletedCount == 0 {
		return errNotFound
	}
	return nil
}

func num(v any) (float64, bool) {
	switch x := v.(type) {
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	case float64:
		return x, true
	case int:
		return float64(x), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	}
	return 0, false
}

// coerce converts an edited value to the BSON type stored before.
func coerce(old bson.RawValue, v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	switch old.Type {
	case bson.TypeString:
		switch x := v.(type) {
		case string:
			return x, nil
		case bool, int32, int64, float64:
			return fmt.Sprint(x), nil
		}
	case bson.TypeInt32, bson.TypeInt64, bson.TypeDouble:
		f, ok := num(v)
		if !ok {
			return nil, fmt.Errorf("%v is not a number (the field holds numbers; type null to clear it)", v)
		}
		whole := f == math.Trunc(f)
		switch {
		case old.Type == bson.TypeDouble || !whole:
			return f, nil
		case old.Type == bson.TypeInt32 && f >= math.MinInt32 && f <= math.MaxInt32:
			return int32(f), nil
		}
		if s, ok := v.(string); ok {
			if n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
				return n, nil // exact beyond 2^53
			}
		}
		return int64(f), nil
	case bson.TypeDecimal128:
		d, err := bson.ParseDecimal128(strings.TrimSpace(fmt.Sprint(v)))
		if err != nil {
			return nil, fmt.Errorf("%v is not a decimal", v)
		}
		return d, nil
	case bson.TypeBoolean:
		switch x := v.(type) {
		case bool:
			return x, nil
		case string:
			if b, err := strconv.ParseBool(strings.TrimSpace(x)); err == nil {
				return b, nil
			}
		case int32, int64, float64:
			f, _ := num(x)
			return f != 0, nil
		}
		return nil, fmt.Errorf("%v is not true or false", v)
	case bson.TypeDateTime:
		switch x := v.(type) {
		case bson.DateTime, time.Time:
			return x, nil
		case string:
			if t, ok := sqlmongo.ParseTime(strings.TrimSpace(x)); ok {
				return t, nil
			}
			return nil, fmt.Errorf("%q is not a date (use 2024-03-01 or 2024-03-01T10:00:00Z)", x)
		case int32, int64, float64:
			f, _ := num(x)
			return time.UnixMilli(int64(f)).UTC(), nil
		}
	case bson.TypeObjectID:
		if s, ok := v.(string); ok {
			id, err := bson.ObjectIDFromHex(strings.TrimSpace(s))
			if err != nil {
				return nil, fmt.Errorf("%q is not an ObjectId (24 hex characters)", s)
			}
			return id, nil
		}
	case bson.TypeEmbeddedDocument, bson.TypeArray:
		var o any
		if err := old.Unmarshal(&o); err == nil {
			return preserve(o, v), nil
		}
	}
	return v, nil
}

// preserve walks an edited value alongside the stored one and keeps stored numeric, date
// and ObjectId types where the edit only changed the value.
func preserve(old, v any) any {
	switch nv := v.(type) {
	case bson.D:
		od, ok := old.(bson.D)
		if !ok {
			return v
		}
		out := make(bson.D, len(nv))
		for i, e := range nv {
			out[i] = e
			for _, o := range od {
				if o.Key == e.Key {
					out[i].Value = preserve(o.Value, e.Value)
					break
				}
			}
		}
		return out
	case bson.A:
		oa, ok := old.(bson.A)
		if !ok {
			return v
		}
		out := make(bson.A, len(nv))
		for i := range nv {
			out[i] = nv[i]
			if i < len(oa) {
				out[i] = preserve(oa[i], nv[i])
			}
		}
		return out
	}
	switch old.(type) {
	case int32, int64, float64, bson.Decimal128:
		if _, isNum := num(v); isNum {
			if _, isStr := v.(string); !isStr {
				raw := bson.RawValue{}
				if t, b, err := bson.MarshalValue(old); err == nil {
					raw = bson.RawValue{Type: t, Value: b}
					if x, err := coerce(raw, v); err == nil {
						return x
					}
				}
			}
		}
	case bson.DateTime:
		if s, ok := v.(string); ok {
			if t, ok := sqlmongo.ParseTime(s); ok {
				return t
			}
		}
	}
	return v
}

// SetFieldScope sets path on many documents of a collection at once. scope is "all",
// "has" (documents that already have the field) or "missing" (documents that do not).
// The value is stored as given (no type coercion). It returns how many documents matched
// and how many changed.
func (c *Conn) SetFieldScope(ctx context.Context, db, coll, path string, value any, scope string) (matched, modified int64, err error) {
	if path == "" || path == "_id" {
		return 0, 0, fmt.Errorf("_id cannot be edited")
	}
	filter := bson.D{}
	switch scope {
	case "all":
	case "has":
		filter = bson.D{{Key: path, Value: bson.D{{Key: "$exists", Value: true}}}}
	case "missing":
		filter = bson.D{{Key: path, Value: bson.D{{Key: "$exists", Value: false}}}}
	default:
		return 0, 0, fmt.Errorf("unknown scope %q", scope)
	}
	col, err := c.collection(db, coll)
	if err != nil {
		return 0, 0, err
	}
	r, err := col.UpdateMany(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: path, Value: value}}}})
	if err != nil {
		return 0, 0, err
	}
	return r.MatchedCount, r.ModifiedCount, nil
}

// CountScope counts the documents SetFieldScope would match.
func (c *Conn) CountScope(ctx context.Context, db, coll, path, scope string) (int64, error) {
	filter := bson.D{}
	switch scope {
	case "all":
	case "has":
		filter = bson.D{{Key: path, Value: bson.D{{Key: "$exists", Value: true}}}}
	case "missing":
		filter = bson.D{{Key: path, Value: bson.D{{Key: "$exists", Value: false}}}}
	default:
		return 0, fmt.Errorf("unknown scope %q", scope)
	}
	col, err := c.collection(db, coll)
	if err != nil {
		return 0, err
	}
	return col.CountDocuments(ctx, filter)
}
