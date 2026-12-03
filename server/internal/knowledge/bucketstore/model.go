// Package bucketstore stores one knowledge world in a bucket: a log of
// create-only slots over a verified checkpoint (ADR 0036).
package bucketstore

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const (
	// historySchema versions history objects; foldedSchema roots and
	// shards; logSchema the marker, checkpoints and slots; prunedSchema
	// prune manifests.
	historySchema    = 1
	foldedSchema     = 1
	logSchema        = 1
	prunedSchema     = 1
	historyBlockSize = 256
	// Fewest power-of-two shards holding docsPerShard documents each; one over
	// maxShardBytes doubles them, and bits never fall. maxShardBits is the most
	// whose root fits an object: 193 bytes a ref, 3 MB at 14 bits, 6 MB at 15.
	docsPerShard  = 256
	maxShardBits  = 14
	maxShardBytes = MaxObjectBytes / 4
	// maxSlotEntries bounds one slot's batch, and readers find the slot holding
	// a sequence within this many names below it: raising it needs a new
	// logSchema.
	maxSlotEntries = 32

	// MaxObjectBytes is the object limit a world's bucket is opened with; a
	// root or shard beyond it fails the checkpoint instead of the create.
	MaxObjectBytes = 4 << 20

	objectPrefix     = "_demarkus/v1/"
	markerKey        = objectPrefix + "head.json"
	checkpointPrefix = objectPrefix + "checkpoints/"
	logPrefix        = objectPrefix + "log/"
	prunedPrefix     = objectPrefix + "pruned/"
)

type objectRef struct {
	Key  string `json:"key"`
	Hash string `json:"hash"`
}

type historyEntry struct {
	Version  int       `json:"version"`
	Blob     objectRef `json:"blob"`
	BodyHash string    `json:"body_hash"`
	Modified string    `json:"modified"`
}

type historyObject struct {
	Schema   int            `json:"schema"`
	PathHash string         `json:"path_hash"`
	First    int            `json:"first"`
	Last     int            `json:"last"`
	Entries  []historyEntry `json:"entries"`
}

type catalogRecord struct {
	Path       string            `json:"path"`
	Title      string            `json:"title"`
	Tags       []string          `json:"tags"`
	Importance string            `json:"importance"`
	Modified   string            `json:"modified"`
	Metadata   map[string]string `json:"metadata"`
}

// blockRef names one history block of a folded entry; the block's key and
// path hash follow from its hash and the entry.
type blockRef struct {
	First int    `json:"first"`
	Last  int    `json:"last"`
	Hash  string `json:"hash"`
}

// foldedEntry is a document in a folded shard: its index entry with its
// history block references.
type foldedEntry struct {
	Path     string        `json:"path"`
	PathHash string        `json:"path_hash"`
	Current  int           `json:"current"`
	Archived bool          `json:"archived"`
	BodyHash string        `json:"body_hash"`
	Modified string        `json:"modified"`
	Catalog  catalogRecord `json:"catalog"`
	History  []blockRef    `json:"history"`
}

type foldedShard struct {
	Schema    int           `json:"schema"`
	ShardBits int           `json:"shard_bits"`
	Shard     string        `json:"shard"`
	Entries   []foldedEntry `json:"entries"`
}

// foldedRoot holds 1<<ShardBits shards; a path lies in the shard its path
// hash's top ShardBits bits number.
type foldedRoot struct {
	Schema        int        `json:"schema"`
	WorldID       string     `json:"world_id"`
	DocumentCount int        `json:"document_count"`
	ShardBits     int        `json:"shard_bits"`
	Shards        []shardRef `json:"shards"`
}

type shardRef struct {
	Shard string `json:"shard"`
	objectRef
}

// markerObject is head.json: written once when the world is created, never on
// the commit path.
type markerObject struct {
	Schema  int    `json:"schema"`
	WorldID string `json:"world_id"`
}

// checkpointObject names the root that holds the world through Sequence.
// Tip is the hash the next slot names as its predecessor, empty when no slot
// precedes it.
type checkpointObject struct {
	Schema   int       `json:"schema"`
	WorldID  string    `json:"world_id"`
	Sequence int64     `json:"sequence"`
	Root     objectRef `json:"root"`
	Tip      string    `json:"tip"`
}

// slotObject is one commit: a batch of changes with contiguous sequences from
// First, chained to its predecessor by Prev.
type slotObject struct {
	Schema  int         `json:"schema"`
	WorldID string      `json:"world_id"`
	First   int64       `json:"first"`
	Store   string      `json:"store"`
	Prev    string      `json:"prev"`
	Entries []slotEntry `json:"entries"`
}

// slotEntry is one committed change and the document state after it. A write
// carries its catalog record and version; an archive transition carries
// neither and keeps the document's.
type slotEntry struct {
	OperationID string         `json:"operation_id"`
	Op          string         `json:"op"`
	Agent       string         `json:"agent,omitempty"`
	User        string         `json:"user,omitempty"`
	Path        string         `json:"path"`
	Current     int            `json:"current"`
	First       int            `json:"first"`
	Archived    bool           `json:"archived"`
	BodyHash    string         `json:"body_hash"`
	Modified    string         `json:"modified"`
	Catalog     *catalogRecord `json:"catalog,omitempty"`
	Version     *historyEntry  `json:"version,omitempty"`
	// At is an archive transition's commit time; Modified stays the
	// document's. Absent from slots written before stores stamped it.
	At string `json:"at,omitempty"`
}

func (slot *slotObject) last() int64 { return slot.First + int64(len(slot.Entries)) - 1 }

// prunedObject is one part of a prune manifest: versions that retention
// pruned by the checkpoint at Sequence, whose blobs collectBlobs deletes.
type prunedObject struct {
	Schema   int           `json:"schema"`
	WorldID  string        `json:"world_id"`
	Sequence int64         `json:"sequence"`
	Entries  []prunedEntry `json:"entries"`
}

// prunedEntry is one pruned version and the blob that held it.
type prunedEntry struct {
	Path    string    `json:"path"`
	Version int       `json:"version"`
	Blob    objectRef `json:"blob"`
}

type modelObject struct {
	Key  string
	Data []byte
}

func immutableJSON(key func(string) string, value any) (modelObject, objectRef, error) {
	data, err := marshalImmutable(value)
	if err != nil {
		return modelObject{}, objectRef{}, err
	}
	hash := hashHex(data)
	objectKey := key(hash)
	return modelObject{Key: objectKey, Data: data}, objectRef{Key: objectKey, Hash: hash}, nil
}

func marshalImmutable(value any) ([]byte, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("marshal canonical JSON: %w", err)
	}
	if !json.Valid(data) {
		return nil, fmt.Errorf("marshal canonical JSON: invalid output")
	}
	return data, nil
}

func decodeImmutable(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("decode canonical JSON: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("decode canonical JSON: trailing value")
		}
		return fmt.Errorf("decode canonical JSON trailer: %w", err)
	}
	canonical, err := marshalImmutable(target)
	if err != nil {
		return err
	}
	if !bytes.Equal(data, canonical) {
		return fmt.Errorf("JSON is not canonical compact encoding")
	}
	return nil
}

func hashHex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func pathHash(path string) string {
	return hashHex([]byte(path))
}

func blobKey(hash string) string {
	return objectPrefix + "blobs/" + hash
}

func historyKey(hash string) string {
	return objectPrefix + "history/" + hash + ".json"
}

func shardKey(shard, hash string) string {
	return objectPrefix + "index/" + shard + "/" + hash + ".json"
}

// shardBitsFor is the folded shard count, as bits, for n documents.
func shardBitsFor(n int) int {
	bits := 0
	for bits < maxShardBits && n > docsPerShard<<bits {
		bits++
	}
	return bits
}

// shardLabel names a folded shard in hex, at least one digit.
func shardLabel(index, bits int) string {
	return fmt.Sprintf("%0*x", max(1, (bits+3)/4), index)
}

// shardOf is the folded shard a valid path hash falls in.
func shardOf(pathHash string, bits int) int {
	prefix, err := strconv.ParseInt(pathHash[:8], 16, 64)
	if err != nil {
		return -1
	}
	return int(prefix >> (32 - bits))
}

// hashPrefix is the top 32 bits of a path hash that validation checked.
func hashPrefix(pathHash string) uint32 {
	prefix, err := strconv.ParseUint(pathHash[:8], 16, 32)
	if err != nil {
		panic("bucketstore: path hash " + pathHash + " is not hex")
	}
	return uint32(prefix)
}

func rootKey(hash string) string {
	return objectPrefix + "roots/" + hash + ".json"
}

func checkpointKey(sequence int64) string {
	return fmt.Sprintf("%s%016x.json", checkpointPrefix, sequence)
}

func slotKey(first int64) string {
	return fmt.Sprintf("%s%016x.json", logPrefix, first)
}

// prunedKey names a manifest part by its checkpoint's sequence, so a listing
// comes in sequence order, and by its hash.
func prunedKey(sequence int64, hash string) string {
	return fmt.Sprintf("%s%016x-%s.json", prunedPrefix, sequence, hash)
}

// prunedOfKey parses the sequence and hash a manifest key names.
func prunedOfKey(key string) (sequence int64, hash string, ok bool) {
	name, ok := strings.CutPrefix(key, prunedPrefix)
	if !ok || len(name) != 16+1+64+len(".json") || name[16] != '-' || !strings.HasSuffix(name, ".json") {
		return 0, "", false
	}
	sequence, ok = parseSequence(name[:16])
	if hash = name[17 : 17+64]; !ok || !validHash(hash) {
		return 0, "", false
	}
	return sequence, hash, true
}

// sequenceOfKey parses the sequence a checkpoint or slot key names.
func sequenceOfKey(key, prefix string) (int64, bool) {
	name, ok := strings.CutPrefix(key, prefix)
	if !ok || len(name) != 16+len(".json") || !strings.HasSuffix(name, ".json") {
		return 0, false
	}
	return parseSequence(name[:16])
}

// parseSequence parses a positive sequence in its 16-hex-digit key spelling.
func parseSequence(digits string) (int64, bool) {
	sequence, err := strconv.ParseInt(digits, 16, 64)
	if err != nil || sequence < 1 || fmt.Sprintf("%016x", sequence) != digits {
		return 0, false
	}
	return sequence, true
}
