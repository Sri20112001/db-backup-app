package agent

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type frameReader struct {
	br *byteReader
}

func (f *frameReader) next() ([]byte, error) {
	n, err := binary.ReadUvarint(f.br)
	if err != nil {
		return nil, err
	}
	if n > 256<<20 {
		return nil, fmt.Errorf("corrupt frame length %d", n)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(f.br, buf); err != nil {
		return nil, fmt.Errorf("truncated frame: %w", err)
	}
	return buf, nil
}

func (f *frameReader) nextUint() (uint64, error) {
	return binary.ReadUvarint(f.br)
}

// RestoreMongoNative replays a native archive into targetDB (created
// implicitly on first insert): collections, documents in batches, indexes.
func RestoreMongoNative(ctx context.Context, uri, targetDB, archivePath string) error {
	client, err := mongoConnect(ctx, uri)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer client.Disconnect(context.Background())
	db := client.Database(targetDB)

	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	br := &byteReader{r: f}
	fr := &frameReader{br: br}

	magic := make([]byte, len(nativeMagic))
	if _, err := io.ReadFull(f, magic); err != nil || string(magic) != nativeMagic {
		return fmt.Errorf("not a VaultGuard mongo archive")
	}
	nColls, err := fr.nextUint()
	if err != nil {
		return fmt.Errorf("corrupt archive header: %w", err)
	}
	for i := uint64(0); i < nColls; i++ {
		nameRaw, err := fr.next()
		if err != nil {
			return fmt.Errorf("collection %d: %w", i, err)
		}
		name := string(nameRaw)
		nIdx, err := fr.nextUint()
		if err != nil {
			return fmt.Errorf("indexes %s: %w", name, err)
		}
		var idxModels []mongo.IndexModel
		for k := uint64(0); k < nIdx; k++ {
			spec, err := fr.next()
			if err != nil {
				return fmt.Errorf("index spec %s: %w", name, err)
			}
			var keys bson.D
			if err := bson.Unmarshal(spec, &keys); err != nil {
				return fmt.Errorf("bad index spec: %w", err)
			}
			// Split key doc from options (name=, unique=, ...).
			var keyDoc bson.D
			var optDoc bson.D
			for _, e := range keys {
				if e.Key == "key" {
					if kd, ok := e.Value.(bson.D); ok {
						keyDoc = kd
						continue
					}
				}
				optDoc = append(optDoc, e)
			}
			if len(keyDoc) == 0 {
				keyDoc = keys // spec already is the key (e.g. {_id:1})
				optDoc = nil
			}
			m := mongo.IndexModel{Keys: keyDoc}
			if len(optDoc) > 0 {
				m.Options = options.Index()
				for _, e := range optDoc {
					switch e.Key {
					case "name":
						if s, ok := e.Value.(string); ok {
							m.Options.SetName(s)
						}
					case "unique":
						if b, ok := e.Value.(bool); ok {
							m.Options.SetUnique(b)
						}
					case "sparse":
						if b, ok := e.Value.(bool); ok {
							m.Options.SetSparse(b)
						}
					case "expireAfterSeconds":
						switch v := e.Value.(type) {
						case int32:
							m.Options.SetExpireAfterSeconds(v)
						case int64:
							m.Options.SetExpireAfterSeconds(int32(v))
						}
					}
				}
			}
			idxModels = append(idxModels, m)
		}
		nDocs, err := fr.nextUint()
		if err != nil {
			return fmt.Errorf("doc count %s: %w", name, err)
		}
		coll := db.Collection(name)
		const batchSize = 500
		batch := make([]interface{}, 0, batchSize)
		flush := func() error {
			if len(batch) == 0 {
				return nil
			}
			if _, err := coll.InsertMany(ctx, batch); err != nil {
				return fmt.Errorf("insert %s: %w", name, err)
			}
			batch = batch[:0]
			return nil
		}
		for d := uint64(0); d < nDocs; d++ {
			raw, err := fr.next()
			if err != nil {
				return fmt.Errorf("doc %d/%s: %w", d, name, err)
			}
			var doc bson.D
			if err := bson.Unmarshal(raw, &doc); err != nil {
				return fmt.Errorf("decode doc: %w", err)
			}
			batch = append(batch, doc)
			if len(batch) >= batchSize {
				if err := flush(); err != nil {
					return err
				}
			}
		}
		if err := flush(); err != nil {
			return err
		}
		if len(idxModels) > 0 {
			if _, err := coll.Indexes().CreateMany(ctx, idxModels); err != nil {
				return fmt.Errorf("create indexes %s: %w", name, err)
			}
		}
	}
	return nil
}

// byteReader adapts *os.File to io.ByteReader.
type byteReader struct {
	r io.Reader
}

func (b *byteReader) Read(p []byte) (int, error) { return b.r.Read(p) }

func (b *byteReader) ReadByte() (byte, error) {
	var one [1]byte
	if _, err := io.ReadFull(b.r, one[:]); err != nil {
		return 0, err
	}
	return one[0], nil
}
