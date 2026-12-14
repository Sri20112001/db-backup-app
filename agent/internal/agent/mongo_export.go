package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"go.mongodb.org/mongo-driver/bson"
)

// ExportMongo backs up dbName in JSON or CSV (native, no tools required),
// gzipping the result when compressed (COMPRESSED job mode).
func ExportMongo(ctx context.Context, uri, dbName, format string, compressed bool) (string, int64, error) {
	var (
		path string
		size int64
		err  error
		ext  string
	)
	switch format {
	case "JSON":
		path, size, err = BackupMongoJSON(ctx, uri, dbName)
		ext = ".json"
	case "CSV":
		path, size, err = BackupMongoCSV(ctx, uri, dbName)
		ext = ".csv"
	default:
		return "", 0, fmt.Errorf("unknown export format %q", format)
	}
	if err != nil {
		return "", 0, err
	}
	_ = ext
	if !compressed {
		return path, size, nil
	}
	gzPath := path + ".gz"
	if err := GzipFile(path, gzPath); err != nil {
		os.Remove(path)
		return "", 0, fmt.Errorf("compress export: %w", err)
	}
	os.Remove(path)
	st, err := os.Stat(gzPath)
	if err != nil {
		os.Remove(gzPath)
		return "", 0, err
	}
	return gzPath, st.Size(), nil
}

// mongoCollectionNames returns regular (non-system, non-view) collections.
func mongoCollectionNames(ctx context.Context, uri, dbName string) ([]string, error) {
	client, err := mongoConnect(ctx, uri)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	defer client.Disconnect(context.Background())
	names, err := client.Database(dbName).ListCollectionNames(ctx, bson.M{
		"name": bson.M{"$not": bson.M{"$regex": "^system\\."}},
		"type": "collection",
	})
	if err != nil {
		return nil, redactMongoURI(uri, err.Error())
	}
	return names, nil
}

// BackupMongoJSON writes one relaxed-EJSON document per line, grouped under
// {"$vg_collection": name} marker lines so restore maps lines back.
func BackupMongoJSON(ctx context.Context, uri, dbName string) (string, int64, error) {
	if err := PrecheckMongo(ctx, uri, dbName); err != nil {
		return "", 0, err
	}
	client, err := mongoConnect(ctx, uri)
	if err != nil {
		return "", 0, fmt.Errorf("connect: %w", err)
	}
	defer client.Disconnect(context.Background())
	db := client.Database(dbName)

	names, err := client.Database(dbName).ListCollectionNames(ctx, bson.M{
		"name": bson.M{"$not": bson.M{"$regex": "^system\\."}},
		"type": "collection",
	})
	if err != nil {
		return "", 0, redactMongoURI(uri, err.Error())
	}

	tmp, err := os.CreateTemp("", "vg-mongojson-*.json")
	if err != nil {
		return "", 0, err
	}
	path := tmp.Name()
	ok := false
	defer func() {
		tmp.Close()
		if !ok {
			os.Remove(path)
		}
	}()
	w := bufio.NewWriter(tmp)
	for _, name := range names {
		if _, err := fmt.Fprintf(w, "{\"$vg_collection\":%q}\n", name); err != nil {
			return "", 0, err
		}
		cur, err := db.Collection(name).Find(ctx, bson.D{})
		if err != nil {
			return "", 0, redactMongoURI(uri, err.Error())
		}
		for cur.Next(ctx) {
			var doc bson.D
			if err := cur.Decode(&doc); err != nil {
				cur.Close(ctx)
				return "", 0, err
			}
			ext, err := bson.MarshalExtJSON(doc, false, false)
			if err != nil {
				cur.Close(ctx)
				return "", 0, err
			}
			if _, err := w.Write(append(ext, '\n')); err != nil {
				cur.Close(ctx)
				return "", 0, err
			}
		}
		cerr := cur.Err()
		cur.Close(ctx)
		if cerr != nil {
			return "", 0, redactMongoURI(uri, cerr.Error())
		}
	}
	if err := w.Flush(); err != nil {
		return "", 0, err
	}
	if err := tmp.Close(); err != nil {
		return "", 0, err
	}
	st, err := os.Stat(path)
	if err != nil {
		os.Remove(path)
		return "", 0, err
	}
	ok = true
	return path, st.Size(), nil
}

// RestoreMongoJSON replays a marker-grouped EJSON-lines file into targetDB.
func RestoreMongoJSON(ctx context.Context, uri, targetDB, path string) error {
	client, err := mongoConnect(ctx, uri)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer client.Disconnect(context.Background())
	db := client.Database(targetDB)

	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	const batchSize = 500
	var coll string
	var batch []interface{}
	flush := func() error {
		if len(batch) == 0 || coll == "" {
			return nil
		}
		if _, err := db.Collection(coll).InsertMany(ctx, batch); err != nil {
			return fmt.Errorf("insert %s: %w", coll, redactMongoURI(uri, firstLine(err.Error())))
		}
		batch = batch[:0]
		return nil
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1024*1024), 16*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var probe struct {
			Coll string `json:"$vg_collection"`
		}
		// Marker detection uses encoding/json: the line is plain JSON and
		// bson.UnmarshalExtJSON would ignore the json tag.
		if err := json.Unmarshal([]byte(line), &probe); err != nil {
			return fmt.Errorf("parse line: %w", err)
		}
		if probe.Coll != "" {
			if err := flush(); err != nil {
				return err
			}
			coll = probe.Coll
			continue
		}
		if coll == "" {
			return fmt.Errorf("document before any collection marker")
		}
		var doc bson.D
		if err := bson.UnmarshalExtJSON([]byte(line), false, &doc); err != nil {
			return fmt.Errorf("parse document: %w", err)
		}
		batch = append(batch, doc)
		if len(batch) >= batchSize {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("read dump: %w", err)
	}
	return flush()
}
