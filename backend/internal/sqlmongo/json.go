package sqlmongo

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// ordered is a JSON object that keeps its key order (bson.D, $sort).
type ordered []struct {
	k string
	v any
}

func (o ordered) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, e := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(e.k)
		v, err := json.Marshal(e.v)
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func obj(kv ...any) ordered {
	o := make(ordered, 0, len(kv)/2)
	for i := 0; i < len(kv); i += 2 {
		o = append(o, struct {
			k string
			v any
		}{kv[i].(string), kv[i+1]})
	}
	return o
}

// jsonable renders BSON values as MongoDB Extended JSON (relaxed), the form the
// UI and mongosh users read: {"$oid": …}, {"$date": …}.
func jsonable(v any) any {
	switch x := v.(type) {
	case map[string]any:
		m := make(map[string]any, len(x))
		for k, y := range x {
			m[k] = jsonable(y)
		}
		return m
	case bson.D:
		o := make(ordered, 0, len(x))
		for _, e := range x {
			o = append(o, obj(e.Key, jsonable(e.Value))...)
		}
		return o
	case []any:
		out := make([]any, len(x))
		for i, y := range x {
			out[i] = jsonable(y)
		}
		return out
	case bson.A:
		return jsonable([]any(x))
	case []Doc:
		out := make([]any, len(x))
		for i, y := range x {
			out[i] = jsonable(y)
		}
		return out
	case []bson.D:
		out := make([]any, len(x))
		for i, y := range x {
			out[i] = jsonable(y)
		}
		return out
	case bson.ObjectID:
		return obj("$oid", x.Hex())
	case time.Time:
		return obj("$date", x.UTC().Format("2006-01-02T15:04:05.000Z"))
	case bson.DateTime:
		return jsonable(x.Time())
	case bson.Binary:
		return obj("$binary", obj("base64", base64.StdEncoding.EncodeToString(x.Data), "subType", fmt.Sprintf("%02x", x.Subtype)))
	case bson.Decimal128:
		return obj("$numberDecimal", x.String())
	case SubRef:
		return obj("$subquery", x.Index+1, "use", x.Mode)
	case bson.MinKey:
		return obj("$minKey", 1)
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return obj("$numberDouble", fmt.Sprint(x))
		}
	}
	return v
}

// MarshalJSON shows the plan with Extended JSON values and only the parts that apply.
func (p *Plan) MarshalJSON() ([]byte, error) {
	o := obj("collection", p.Collection, "kind", p.Kind)
	if p.Database != "" {
		o = append(o, obj("database", p.Database)...)
	}
	add := func(k string, v any, ok bool) {
		if ok {
			o = append(o, obj(k, jsonable(v))...)
		}
	}
	add("filter", p.Filter, p.Filter != nil || p.Kind == "update" || p.Kind == "delete")
	add("projection", p.Projection, len(p.Projection) > 0)
	add("sort", p.Sort, len(p.Sort) > 0)
	add("skip", p.Skip, p.Skip > 0)
	add("limit", p.Limit, p.Limit > 0)
	add("pipeline", p.Pipeline, len(p.Pipeline) > 0)
	add("documents", p.Documents, len(p.Documents) > 0)
	add("update", p.Update, p.Update != nil)
	add("multi", p.Multi, p.Kind == "update" || p.Kind == "delete")
	add("emptyRow", p.EmptyRow, len(p.EmptyRow) > 0)
	add("column", p.Column, p.Column != "" && len(p.Subqueries) == 0 && p.Kind != "insert")
	if len(p.Subqueries) > 0 {
		o = append(o, obj("subqueries", p.Subqueries)...)
	}
	return json.Marshal(o)
}

// JSON renders any plan fragment as Extended JSON (used by tests and logs).
func JSON(v any) string {
	b, err := json.Marshal(jsonable(v))
	if err != nil {
		return fmt.Sprintf("<%v>", err)
	}
	return string(b)
}
