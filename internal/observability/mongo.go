package observability

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// MongoMetricsAddr is where easyopen5gs-api serves MongoDB's metrics for
// Prometheus (job "mongodb"): loopback only, plain HTTP.
//
// Ubuntu's prometheus-mongodb-exporter (a 2018 build) can't talk to
// MongoDB 8.0 (it only ever reports mongodb_up 0), so the API, which
// already holds a MongoDB client for the subscribers, reads serverStatus
// and dbStats itself on every scrape.
const MongoMetricsAddr = "127.0.0.1:9216"

// MongoSource is what the MongoDB metrics are read from: a database
// handle for the Open5GS database, or an error when MongoDB can't be
// reached (mongodb_up is then 0).
type MongoSource func(ctx context.Context) (*mongo.Database, error)

// MongoMetrics serves MongoDB's serverStatus and dbStats, and the number of
// provisioned subscribers, in the Prometheus text format.
type MongoMetrics struct {
	Source MongoSource
	Log    *slog.Logger
	mu     sync.Mutex
}

// ServeHTTP answers a scrape. Every metric is read when Prometheus asks,
// so nothing runs between scrapes.
func (m *MongoMetrics) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/metrics" {
		http.NotFound(w, r)
		return
	}
	// One scrape at a time: Prometheus scrapes every 15 s and times out
	// after 10 s.
	m.mu.Lock()
	defer m.mu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	var e expo
	up := 0.0
	if db, err := m.Source(ctx); err == nil {
		var status, stats bson.M
		if err = db.Client().Database("admin").RunCommand(ctx, bson.D{{Key: "serverStatus", Value: 1}}).Decode(&status); err == nil {
			up = 1
			serverStatusMetrics(&e, status)
			if err := db.RunCommand(ctx, bson.D{{Key: "dbStats", Value: 1}}).Decode(&stats); err == nil {
				dbStatsMetrics(&e, db.Name(), stats)
			}
			if n, err := db.Collection("subscribers").EstimatedDocumentCount(ctx); err == nil {
				e.add("open5gs_subscribers", "gauge", "Subscribers provisioned in the Open5GS database (its subscribers collection).", nil, float64(n))
			}
		}
		if err != nil && m.Log != nil {
			m.Log.Debug("mongodb metrics", "err", err)
		}
	}
	e.add("mongodb_up", "gauge", "Whether easyopen5gs-api could read MongoDB's serverStatus (1) or not (0).", nil, up)
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = io.WriteString(w, e.String())
}

// ServeMongoMetrics serves m on addr until ctx ends.
func ServeMongoMetrics(ctx context.Context, addr string, m *MongoMetrics) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: m, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 20 * time.Second}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	go func() { _ = srv.Serve(ln) }()
	return nil
}

func serverStatusMetrics(e *expo, s bson.M) {
	num := func(path ...string) (float64, bool) { return lookupNum(s, path...) }
	if v, ok := num("uptime"); ok {
		e.add("mongodb_uptime_seconds", "gauge", "Time since mongod started.", nil, v)
	}
	for _, st := range []string{"current", "available", "active"} {
		if v, ok := num("connections", st); ok {
			e.add("mongodb_connections", "gauge", "Client connections: current (open), available (left before the limit) and active (running an operation).", labels{"state", st}, v)
		}
	}
	if v, ok := num("connections", "totalCreated"); ok {
		e.add("mongodb_connections_created_total", "counter", "Connections opened since mongod started.", nil, v)
	}
	for _, op := range []string{"insert", "query", "update", "delete", "getmore", "command"} {
		if v, ok := num("opcounters", op); ok {
			e.add("mongodb_op_counters_total", "counter", "Operations by type since mongod started (serverStatus opcounters).", labels{"type", op}, v)
		}
	}
	for _, op := range []string{"deleted", "inserted", "returned", "updated"} {
		if v, ok := num("metrics", "document", op); ok {
			e.add("mongodb_document_ops_total", "counter", "Documents deleted, inserted, returned and updated (serverStatus metrics.document).", labels{"op", op}, v)
		}
	}
	if v, ok := num("network", "bytesIn"); ok {
		e.add("mongodb_network_bytes_total", "counter", "Network bytes received (in) and sent (out) by mongod.", labels{"direction", "in"}, v)
	}
	if v, ok := num("network", "bytesOut"); ok {
		e.add("mongodb_network_bytes_total", "counter", "Network bytes received (in) and sent (out) by mongod.", labels{"direction", "out"}, v)
	}
	if v, ok := num("network", "numRequests"); ok {
		e.add("mongodb_network_requests_total", "counter", "Requests mongod received.", nil, v)
	}
	for _, t := range []string{"resident", "virtual"} {
		if v, ok := num("mem", t); ok {
			e.add("mongodb_memory_bytes", "gauge", "mongod's resident and virtual memory.", labels{"type", t}, v*1024*1024)
		}
	}
	for t, key := range map[string]string{"used": "bytes currently in the cache", "dirty": "tracked dirty bytes in the cache", "max": "maximum bytes configured"} {
		if v, ok := num("wiredTiger", "cache", key); ok {
			e.add("mongodb_wiredtiger_cache_bytes", "gauge", "WiredTiger cache: bytes in use, dirty bytes, and the configured maximum.", labels{"type", t}, v)
		}
	}
	for _, t := range []string{"regular", "warning", "msg", "user", "rollovers"} {
		if v, ok := num("asserts", t); ok {
			e.add("mongodb_asserts_total", "counter", "Assertions raised since mongod started, by type (user asserts include failed queries and duplicate keys).", labels{"type", t}, v)
		}
	}
	for _, t := range []string{"readers", "writers"} {
		if v, ok := num("globalLock", "currentQueue", t); ok {
			e.add("mongodb_global_lock_queue", "gauge", "Operations waiting for a lock.", labels{"type", t}, v)
		}
	}
}

func dbStatsMetrics(e *expo, db string, s bson.M) {
	for _, m := range []struct{ key, name, help string }{
		{"collections", "mongodb_db_collections", "Collections in the database."},
		{"objects", "mongodb_db_objects", "Documents in the database."},
		{"dataSize", "mongodb_db_data_bytes", "Uncompressed size of the database's documents."},
		{"storageSize", "mongodb_db_storage_bytes", "Disk space allocated to the database's collections."},
		{"indexSize", "mongodb_db_index_bytes", "Disk space allocated to the database's indexes."},
	} {
		if v, ok := lookupNum(s, m.key); ok {
			e.add(m.name, "gauge", m.help, labels{"db", db}, v)
		}
	}
}

// lookupNum reads a number at a path in a decoded document.
func lookupNum(m bson.M, path ...string) (float64, bool) {
	var cur any = m
	for _, p := range path {
		switch d := cur.(type) {
		case bson.M:
			cur = d[p]
		case bson.D:
			var next any
			for _, el := range d {
				if el.Key == p {
					next = el.Value
				}
			}
			cur = next
		default:
			return 0, false
		}
	}
	switch v := cur.(type) {
	case int32:
		return float64(v), true
	case int64:
		return float64(v), true
	case float64:
		return v, true
	case bool:
		if v {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

// labels is one label pair (name, value), or none.
type labels []string

// expo builds a Prometheus text exposition: each metric's HELP and TYPE
// once, then its samples.
type expo struct {
	order []string
	meta  map[string][2]string
	lines map[string][]string
}

func (e *expo) add(name, typ, help string, l labels, v float64) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return
	}
	if e.meta == nil {
		e.meta, e.lines = map[string][2]string{}, map[string][]string{}
	}
	if _, ok := e.meta[name]; !ok {
		e.order = append(e.order, name)
		e.meta[name] = [2]string{typ, help}
	}
	sample := name
	if len(l) == 2 {
		sample += fmt.Sprintf(`{%s=%q}`, l[0], l[1])
	}
	e.lines[name] = append(e.lines[name], sample+" "+strconv.FormatFloat(v, 'f', -1, 64))
}

func (e *expo) String() string {
	var b strings.Builder
	for _, n := range e.order {
		m := e.meta[n]
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n", n, m[1], n, m[0])
		ls := e.lines[n]
		sort.Strings(ls)
		for _, l := range ls {
			b.WriteString(l + "\n")
		}
	}
	return b.String()
}

// MongoURISource connects to the MongoDB at uri on first use and keeps the
// client; a failed ping drops it, so the next scrape reconnects.
func MongoURISource(uri string, connect func(ctx context.Context, uri string) (*mongo.Client, string, error)) MongoSource {
	var (
		mu     sync.Mutex
		client *mongo.Client
		dbName string
	)
	return func(ctx context.Context) (*mongo.Database, error) {
		mu.Lock()
		defer mu.Unlock()
		if client != nil {
			if err := client.Ping(ctx, nil); err == nil {
				return client.Database(dbName), nil
			}
			_ = client.Disconnect(context.WithoutCancel(ctx))
			client = nil
		}
		c, db, err := connect(ctx, uri)
		if err != nil {
			return nil, err
		}
		client, dbName = c, db
		return client.Database(dbName), nil
	}
}
