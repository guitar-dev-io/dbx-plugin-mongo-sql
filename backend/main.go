package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/local/dbx-plugin-mongo-sql/internal/mongoexec"
	"github.com/local/dbx-plugin-mongo-sql/internal/sqlmongo"
	dbx "github.com/t8y2/dbx/plugins/sdk/go/dbx-plugin-sdk"
)

const (
	connectTimeout = 10 * time.Second
	queryTimeout   = 30 * time.Second
)

type plugin struct {
	mu    sync.Mutex
	conns map[string]*mongoexec.Conn
	prefs preferenceStore
}

func obj(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func text(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func connectionID(v map[string]any) string {
	if id := text(v["connectionId"]); id != "" {
		return id
	}
	if id := text(v["connection_id"]); id != "" {
		return id
	}
	return text(obj(v["connection"])["id"])
}

// resolve follows DBX's hydrated payload: non-secret fields in external_config,
// secrets in connection_secrets, with flat keys accepted for dev hosts and tests.
func resolve(v map[string]any) (uri, database string, err error) {
	conn := obj(v["connection"])
	external := obj(conn["external_config"])
	if external == nil {
		external = obj(conn["config"])
	}
	if external == nil {
		if enc := text(conn["config_json"]); enc != "" {
			if e := json.Unmarshal([]byte(enc), &external); e != nil {
				return "", "", errors.New("invalid connection config_json")
			}
		}
	}
	pick := func(key string, sources ...map[string]any) string {
		for _, s := range sources {
			if x := text(s[key]); x != "" {
				return x
			}
		}
		return ""
	}
	uri = pick("uri", obj(conn["connection_secrets"]), conn, v)
	database = pick("database", external, conn, v)
	if uri == "" {
		return "", "", errors.New("connection string (uri) is required")
	}
	if !strings.HasPrefix(uri, "mongodb://") && !strings.HasPrefix(uri, "mongodb+srv://") {
		return "", "", errors.New("connection string must start with mongodb:// or mongodb+srv://")
	}
	return uri, database, nil
}

func (p *plugin) get(v map[string]any) (*mongoexec.Conn, *dbx.PluginError) {
	id := connectionID(v)
	if id == "" {
		return nil, dbx.NewError(-32602, "missing connectionId")
	}
	p.mu.Lock()
	c := p.conns[id]
	p.mu.Unlock()
	if c == nil {
		return nil, dbx.NewError(-32000, "connection is not connected")
	}
	return c, nil
}

func fail(err error) *dbx.PluginError { return dbx.NewError(-32000, err.Error()) }

func (p *plugin) Handle(_ dbx.RequestContext, method string, raw json.RawMessage, _ *dbx.Emitter) (any, *dbx.PluginError) {
	v := map[string]any{}
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, dbx.NewError(-32602, "invalid JSON parameters")
		}
	}
	switch method {
	case "connection/test", "connection/connect":
		uri, database, err := resolve(v)
		if err != nil {
			if method == "connection/test" {
				return map[string]any{"success": false, "message": err.Error()}, nil
			}
			return nil, fail(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
		defer cancel()
		c, err := mongoexec.Connect(ctx, uri, database)
		if err != nil {
			if method == "connection/test" {
				return map[string]any{"success": false, "message": err.Error()}, nil
			}
			return nil, fail(err)
		}
		info := map[string]any{"success": true, "version": c.Version(ctx), "platform": "mongodb", "database": c.Database, "message": "Connected"}
		if method == "connection/test" {
			c.Close()
			return info, nil
		}
		id := connectionID(v)
		if id == "" {
			c.Close()
			return nil, dbx.NewError(-32602, "missing connection id")
		}
		p.mu.Lock()
		if old := p.conns[id]; old != nil {
			old.Close()
		}
		p.conns[id] = c
		p.mu.Unlock()
		info["connectionId"] = id
		return info, nil
	case "connection/disconnect":
		id := connectionID(v)
		p.mu.Lock()
		if c := p.conns[id]; c != nil {
			c.Close()
			delete(p.conns, id)
		}
		p.mu.Unlock()
		return map[string]any{"success": true}, nil
	case "sql/translate":
		plan, err := sqlmongo.Translate(text(v["sql"]))
		if err != nil {
			return nil, fail(err)
		}
		return plan, nil
	case "sql/execute":
		c, perr := p.get(v)
		if perr != nil {
			return nil, perr
		}
		plan, err := sqlmongo.Translate(text(v["sql"]))
		if err != nil {
			return nil, fail(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()
		maxRows, _ := v["maxRows"].(float64)
		res, err := c.ExecuteMax(ctx, text(v["database"]), plan, int64(maxRows))
		if err != nil {
			return nil, fail(err)
		}
		return res, nil
	case "doc/get", "doc/set", "doc/replace", "doc/insert", "doc/delete":
		c, perr := p.get(v)
		if perr != nil {
			return nil, perr
		}
		ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()
		doc, err := p.editDoc(ctx, c, method, v)
		if err != nil {
			return nil, fail(err)
		}
		return map[string]any{"doc": doc}, nil
	case "mongo/databases":
		c, perr := p.get(v)
		if perr != nil {
			return nil, perr
		}
		ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()
		names, err := c.Databases(ctx)
		if err != nil {
			return nil, fail(err)
		}
		return map[string]any{"databases": names, "current": c.Database}, nil
	case "ui/preferences-get", "ui/preferences-set":
		return p.prefs.handle(method, v)
	case "image/fetch":
		data, err := fetchImage(text(v["url"]))
		if err != nil {
			return nil, fail(err)
		}
		return map[string]any{"dataUrl": data}, nil
	case "mongo/collections":
		c, perr := p.get(v)
		if perr != nil {
			return nil, perr
		}
		ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()
		names, err := c.Collections(ctx, text(v["database"]))
		if err != nil {
			return nil, fail(err)
		}
		return map[string]any{"collections": names}, nil
	}
	return nil, dbx.MethodNotFound(method)
}

// editDoc runs a grid edit. Values travel as Extended JSON: "id" as a JSON value,
// "value" and "doc" as JSON text.
func (p *plugin) editDoc(ctx context.Context, c *mongoexec.Conn, method string, v map[string]any) (map[string]any, error) {
	db, coll := text(v["database"]), text(v["collection"])
	var id any
	if method != "doc/insert" {
		raw, err := json.Marshal(v["id"])
		if err != nil || v["id"] == nil {
			return nil, errors.New("missing document _id")
		}
		if id, err = mongoexec.ParseExt(string(raw)); err != nil {
			return nil, err
		}
	}
	switch method {
	case "doc/get":
		return c.GetDoc(ctx, db, coll, id)
	case "doc/set":
		val, err := mongoexec.ParseExt(text(v["value"]))
		if err != nil {
			return nil, err
		}
		if scope := text(v["scope"]); scope != "" && scope != "one" {
			if dry, _ := v["dryRun"].(bool); dry {
				n, err := c.CountScope(ctx, db, coll, text(v["path"]), scope)
				if err != nil {
					return nil, err
				}
				return map[string]any{"matched": n}, nil
			}
			matched, modified, err := c.SetFieldScope(ctx, db, coll, text(v["path"]), val, scope)
			if err != nil {
				return nil, err
			}
			return map[string]any{"matched": matched, "modified": modified}, nil
		}
		keep, _ := v["keepType"].(bool)
		return c.SetField(ctx, db, coll, id, text(v["path"]), val, keep)
	case "doc/delete":
		return nil, c.DeleteDoc(ctx, db, coll, id)
	}
	doc, err := mongoexec.ParseExtDoc(text(v["doc"]))
	if err != nil {
		return nil, err
	}
	if method == "doc/insert" {
		return c.InsertDoc(ctx, db, coll, doc)
	}
	return c.ReplaceDoc(ctx, db, coll, id, doc)
}

func main() {
	p := &plugin{conns: map[string]*mongoexec.Conn{}}
	srv := dbx.NewServer(dbx.Metadata{ID: "io.local.mongo-sql", Version: "0.0.6", Capabilities: []string{"connections"}}, p)
	if err := srv.Serve(); err != nil {
		log.Fatal(err)
	}
}
