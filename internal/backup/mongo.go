package backup

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os/exec"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/paulmataruso/easyopen5gs/internal/open5gs"
)

// MongoTools is the local MongoDB: dumped and restored with MongoDB's own
// tools (mongodump, mongorestore; the mongodb-database-tools package that
// comes with mongodb-org), counted with the Go driver.
type MongoTools struct {
	// URI is the server (no database), mongodb://127.0.0.1:27017 when "".
	URI string
}

func (m MongoTools) uri() string {
	if m.URI == "" {
		return "mongodb://127.0.0.1:27017"
	}
	return m.URI
}

func (m MongoTools) tool(name string) error {
	if _, err := exec.LookPath(name); err != nil {
		return fmt.Errorf("%s is not installed (MongoDB's database tools, package mongodb-database-tools): %w", name, err)
	}
	return nil
}

// Dump writes the open5gs database as a gzipped archive.
func (m MongoTools) Dump(ctx context.Context, w io.Writer) error {
	if err := m.tool("mongodump"); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Hour)
	defer cancel()
	return run(ctx, nil, w, "mongodump", "--quiet", "--uri="+m.uri(), "--db="+MongoDB, "--archive", "--gzip")
}

// Restore drops the open5gs database and loads the archive into it, so it
// holds exactly what the backup held (indexes included).
func (m MongoTools) Restore(ctx context.Context, r io.Reader) error {
	if err := m.tool("mongorestore"); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Hour)
	defer cancel()
	c, _, err := open5gs.Connect(ctx, m.uri()+"/"+MongoDB)
	if err != nil {
		return err
	}
	err = c.Database(MongoDB).Drop(ctx)
	_ = c.Disconnect(context.WithoutCancel(ctx))
	if err != nil {
		return fmt.Errorf("drop the %s database: %w", MongoDB, err)
	}
	return run(ctx, bufio.NewReaderSize(r, 1<<20), io.Discard, "mongorestore", "--quiet", "--uri="+m.uri(),
		"--nsInclude="+MongoDB+".*", "--drop", "--archive", "--gzip")
}

// Count returns the documents in the named collections of open5gs.
func (m MongoTools) Count(ctx context.Context, collections ...string) (map[string]int, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	c, _, err := open5gs.Connect(ctx, m.uri()+"/"+MongoDB)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Disconnect(context.WithoutCancel(ctx)) }()
	out := map[string]int{}
	for _, name := range collections {
		n, err := c.Database(MongoDB).Collection(name).CountDocuments(ctx, bson.D{})
		if err != nil {
			return nil, err
		}
		out[name] = int(n)
	}
	return out, nil
}

// Size is the open5gs database's data and index size.
func (m MongoTools) Size(ctx context.Context) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	c, _, err := open5gs.Connect(ctx, m.uri()+"/"+MongoDB)
	if err != nil {
		return 0, err
	}
	defer func() { _ = c.Disconnect(context.WithoutCancel(ctx)) }()
	var st struct {
		DataSize  float64 `bson:"dataSize"`
		IndexSize float64 `bson:"indexSize"`
	}
	if err := c.Database(MongoDB).RunCommand(ctx, bson.D{{Key: "dbStats", Value: 1}}).Decode(&st); err != nil {
		return 0, err
	}
	return int64(st.DataSize + st.IndexSize), nil
}
