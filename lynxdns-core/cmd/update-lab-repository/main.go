// This command creates ONLY a local audit fixture. Do not use its single-key
// repository or temporary seed to release LynxDNS.
package main

import (
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/sigstore/sigstore/pkg/signature"
	"github.com/theupdateframework/go-tuf/v2/metadata"
)

func must(err error) {
	if err != nil {
		panic(err)
	}
}
func main() {
	out := flag.String("lab-repo", "", "local audit repository path")
	seedFile := flag.String("lab-seed", "", "local audit seed")
	binary := flag.String("binary", "", "audit release binary")
	version := flag.String("version", "", "audit release version")
	build := flag.String("build", "", "audit build marker")
	sequence := flag.Int64("sequence", 1, "TUF metadata sequence")
	flag.Parse()
	if *out == "" || *seedFile == "" || *binary == "" || *version == "" || *build == "" || *sequence < 1 {
		flag.Usage()
		os.Exit(2)
	}
	seed, err := os.ReadFile(*seedFile)
	if os.IsNotExist(err) {
		seed = make([]byte, ed25519.SeedSize)
		_, err = rand.Read(seed)
		must(err)
		must(os.WriteFile(*seedFile, seed, 0600))
	} else {
		must(err)
	}
	key := ed25519.NewKeyFromSeed(seed)
	signer, err := signature.LoadSigner(key, crypto.Hash(0))
	must(err)
	pub, err := metadata.KeyFromPublicKey(key.Public())
	must(err)
	expires := time.Now().UTC().Add(24 * time.Hour)
	root := metadata.Root(expires)
	root.Signed.ConsistentSnapshot = true
	for _, role := range []string{metadata.ROOT, metadata.TARGETS, metadata.SNAPSHOT, metadata.TIMESTAMP} {
		must(root.Signed.AddKey(pub, role))
	}
	_, err = root.Sign(signer)
	must(err)
	p := filepath.Join(*out, "metadata")
	must(os.MkdirAll(p, 0700))
	data, err := root.ToBytes(false)
	must(err)
	must(os.WriteFile(filepath.Join(p, "1.root.json"), data, 0600))
	bytes, err := os.ReadFile(*binary)
	must(err)
	path := "openwrt/linux-amd64/lynxdns"
	tdata, err := metadata.TargetFile().FromBytes(path, bytes, "sha256")
	must(err)
	c, err := json.Marshal(map[string]any{"version": *version, "platform": "linux-amd64", "format": 1, "notes": "LynxDNS iStoreOS audit fixture", "build": *build})
	must(err)
	raw := json.RawMessage(c)
	tdata.Custom = &raw
	targets := metadata.Targets(expires)
	targets.Signed.Version = *sequence
	targets.Signed.Targets[path] = tdata
	_, err = targets.Sign(signer)
	must(err)
	data, err = targets.ToBytes(false)
	must(err)
	suffix := strconv.FormatInt(*sequence, 10)
	must(os.WriteFile(filepath.Join(p, suffix+".targets.json"), data, 0600))
	snapshot := metadata.Snapshot(expires)
	snapshot.Signed.Version = *sequence
	snapshot.Signed.Meta["targets.json"] = metadata.MetaFile(*sequence)
	_, err = snapshot.Sign(signer)
	must(err)
	data, err = snapshot.ToBytes(false)
	must(err)
	must(os.WriteFile(filepath.Join(p, suffix+".snapshot.json"), data, 0600))
	timestamp := metadata.Timestamp(expires)
	timestamp.Signed.Version = *sequence
	timestamp.Signed.Meta["snapshot.json"] = metadata.MetaFile(*sequence)
	_, err = timestamp.Sign(signer)
	must(err)
	data, err = timestamp.ToBytes(false)
	must(err)
	must(os.WriteFile(filepath.Join(p, "timestamp.json"), data, 0600))
	folder := filepath.Join(*out, "targets", "openwrt", "linux-amd64")
	must(os.MkdirAll(folder, 0700))
	must(os.WriteFile(filepath.Join(folder, hex.EncodeToString(tdata.Hashes["sha256"])+".lynxdns"), bytes, 0600))
	fmt.Println("Local audit fixture generated; not for release")
}
