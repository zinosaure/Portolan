package main

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func unhex(t *testing.T, text string) []byte {
	t.Helper()
	raw, err := hex.DecodeString(text)
	if err != nil {
		t.Fatal(err)
	}

	return raw
}

// The values of draft-irtf-cfrg-cpace, appendix B.1. CpaceTest.java checks the app with the same.
func TestCpace(t *testing.T) {
	code, context, session := []byte("Password"), []byte("\x0bA_initiator\x0bB_responder"), unhex(t, "7e4b4791d6a8ef019b936c79fb7f2c57")
	first, second := unhex(t, "21b4f4bd9e64ed355c3eb676a28ebedaf6d8f17bdc365995b319097153044080"), unhex(t, "848b0779ff415f0af4ea14df9dd1d3c29ac41d836c7808896c4eba19c51ac40a")

	if got := cpaceBase(code, context, session); !bytes.Equal(got, unhex(t, "d04bf6d41f6a289632a2e929fa29bebd51092512a7829fdde7d314b62f05a73f")) {
		t.Fatalf("base %x", got)
	}
	ya, _ := cpaceShare(first, code, context, session)
	yb, _ := cpaceShare(second, code, context, session)

	if !bytes.Equal(ya, unhex(t, "1d13c89278cdadd826f6d8d7f887701430f8380ddc17611cdd6dc989ce0c9f32")) ||
		!bytes.Equal(yb, unhex(t, "248cccf6d5cdc3646f0ad593f9e6cef4e69d4945f8372e623512ecea32185623")) {
		t.Fatalf("shares %x %x", ya, yb)
	}

	for _, one := range [][2][]byte{{first, yb}, {second, ya}} {
		shared, err := x25519(one[0], one[1])
		if err != nil || !bytes.Equal(shared, unhex(t, "5b067effbdc0b2a0e1d907b21ebb25cfedb96a852179a847c37e43ee71322c6b")) {
			t.Fatalf("shared %x %v", shared, err)
		}

		if key := cpaceKey(shared, session, ya, []byte("ADa"), yb, []byte("ADb")); !bytes.Equal(key, unhex(t,
			"6e19b875f7a561d6b3ca3dbb9ef42ac55de3e717881018204b8922b4d5e53bb2aa82c300bea7b65d2b671da71922ddf6472301b79bc270adfa8bf413285f2263")) {
			t.Fatalf("key %x", key)
		}
	}

	// Points that would give a key anyone knows.
	for _, point := range []string{"0000000000000000000000000000000000000000000000000000000000000000", "0100000000000000000000000000000000000000000000000000000000000000",
		"ecffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff7f", "e0eb7a7c3b41b8ae1656e3faf19fc46ada098deb9c32b1fd866205165f49b800",
		"0000000000000000000000000000000000000000000000000000000000000080"} {
		if _, _, err := answerPairing(cpaceContext, "123456", session, unhex(t, point)); err == nil {
			t.Errorf("%s accepted", point)
		}
	}
}

func TestJoined(t *testing.T) {
	if got := joined(nil, []byte("1234")); !bytes.Equal(got, unhex(t, "000431323334")) {
		t.Errorf("%x", got)
	}

	if got := joined(make([]byte, 128)); !bytes.Equal(got[:3], []byte{0x80, 1, 0}) || len(got) != 130 {
		t.Errorf("%x", got)
	}
}
