package webpush

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"testing"
)

func decode(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestEncryptMatchesRFC8291AppendixA pins the encryption to the example message of the RFC, with
// its fixed sender key and salt.
func TestEncryptMatchesRFC8291AppendixA(t *testing.T) {
	senderKey, err := ecdh.P256().NewPrivateKey(decode(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	receiverPublic := decode(t, "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4")
	auth := decode(t, "BTBZMqHH6r4Tts7J_aSIgg")
	salt := decode(t, "DGv6ra1nlYgDCS1FRnbzlw")

	body, err := encrypt([]byte("When I grow up, I want to be a watermelon"), receiverPublic, auth, salt, senderKey, 0)
	if err != nil {
		t.Fatal(err)
	}

	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if got := base64.RawURLEncoding.EncodeToString(body); got != want {
		t.Errorf("body = %s, want %s", got, want)
	}
}

func TestEncryptRefusesWhatDoesNotFit(t *testing.T) {
	key, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	public := key.PublicKey().Bytes()

	if _, err := Encrypt(make([]byte, MaxPlaintext), public, auth, 0); err != nil {
		t.Errorf("the longest message: %v", err)
	}
	if _, err := Encrypt(make([]byte, MaxPlaintext+1), public, auth, 0); err == nil {
		t.Error("a message over the limit was encrypted")
	}
	if _, err := Encrypt([]byte("x"), public, auth[:8], 0); err == nil {
		t.Error("a short auth secret was accepted")
	}
	if _, err := Encrypt([]byte("x"), public[:10], auth, 0); err == nil {
		t.Error("a broken public key was accepted")
	}
}

func TestEncryptPadsToAMultiple(t *testing.T) {
	key, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	for _, length := range []int{0, 1, 100, 255, 256, 700} {
		body, err := Encrypt(make([]byte, length), key.PublicKey().Bytes(), auth, 256)
		if err != nil {
			t.Fatal(err)
		}
		wantRecord := (length + 1 + 255) / 256 * 256
		if got := len(body) - headerSize - tagSize; got != wantRecord {
			t.Errorf("%d bytes: the record has %d bytes, want %d", length, got, wantRecord)
		}
	}
}
