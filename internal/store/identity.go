package store

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// Identity 是这台设备的身份：一对 Ed25519 密钥，公钥即设备 ID。
type Identity struct {
	ID   string // 公钥的 base64url
	priv ed25519.PrivateKey
}

// LoadIdentity 读身份，第一次用时生成。身份写好就不再变，所以一开始就存两份一样的，坏了一份用另一份。
// 两份都坏了就换一个新的（坏的改名留着），notice 是要告诉用户的话：这台电脑变成了一个新成员。
func LoadIdentity(dir string) (id *Identity, notice string, err error) {
	path := filepath.Join(dir, "identity.key")
	var seed []byte
	_, err = LoadKept(path, func(data []byte) (e error) {
		if seed, e = hex.DecodeString(strings.TrimSpace(string(data))); e == nil && len(seed) != ed25519.SeedSize {
			e = errors.New("长度不对")
		}
		return e
	})
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, ErrDamaged):
		if errors.Is(err, ErrDamaged) {
			notice = "这台电脑的身份记录坏了，已经换了一个新的：同事会看到一个新成员，你以前写的批注不能再改、再删。"
		}
		seed = make([]byte, ed25519.SeedSize)
		if _, err := rand.Read(seed); err != nil {
			return nil, "", err
		}
		if err := writeIdentity(path, seed); err != nil {
			return nil, "", err
		}
	case err != nil:
		return nil, "", err
	}
	// 第二份。没有、坏了的补上，没补成也不耽误用，下次打开再补
	if data, _ := os.ReadFile(path + bakExt); strings.TrimSpace(string(data)) != hex.EncodeToString(seed) {
		if err := writeIdentity(path+bakExt, seed); err != nil {
			log.Printf("身份的第二份没有存成：%v", err)
		}
	}
	return identityFromSeed(seed), notice, nil
}

func identityFromSeed(seed []byte) *Identity {
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)
	return &Identity{ID: base64.RawURLEncoding.EncodeToString(pub), priv: priv}
}

func writeIdentity(path string, seed []byte) error {
	return writeFile(path, []byte(hex.EncodeToString(seed)), 0o600, true)
}

// ValidDeviceID 判断是不是合法的设备 ID（Ed25519 公钥的 base64url）。
// 解码时会忽略换行，所以再编回去比一遍，同一把公钥只认一种写法。
func ValidDeviceID(id string) bool {
	pub, err := base64.RawURLEncoding.DecodeString(id)
	return err == nil && len(pub) == ed25519.PublicKeySize && base64.RawURLEncoding.EncodeToString(pub) == id
}

// DeviceCode 是给人看的短设备码，例如 3F9A-C21B。
func DeviceCode(id string) string {
	sum := sha256.Sum256([]byte(id))
	h := strings.ToUpper(hex.EncodeToString(sum[:4]))
	return h[:4] + "-" + h[4:]
}

// AuthorTag 嵌在批注 ID 的前半段，用来在没有原始记录时也能判断"是不是作者本人"。
func AuthorTag(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:8])
}

func RandomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (i *Identity) Sign(r *Record) error {
	c := *r
	c.Sig = ""
	sig, err := i.signJSON(&c)
	r.Sig = sig
	return err
}

func verifyRecord(r *Record) bool {
	c := *r
	c.Sig = ""
	return verifyJSON(r.Author, r.Sig, &c)
}

// signJSON 对 v 的 JSON 签名。v 里的签名字段要先清空。
func (i *Identity) signJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(ed25519.Sign(i.priv, b)), nil
}

func verifyJSON(author, sig string, v any) bool {
	pub, err := base64.RawURLEncoding.DecodeString(author)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return false
	}
	s, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		return false
	}
	b, err := json.Marshal(v)
	if err != nil {
		return false
	}
	return ed25519.Verify(ed25519.PublicKey(pub), b, s)
}
