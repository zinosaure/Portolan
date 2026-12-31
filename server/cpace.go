package main

import (
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"errors"
	"math/big"
	"slices"
)

// CPace turns a short code known on both sides into a long key, over a network that anyone may read or alter
// (draft-irtf-cfrg-cpace, X25519 and SHA-512). Six digits cannot encrypt anything by themselves: whoever saw the
// exchange would try the million of them at leisure. Here each guess takes an exchange with the server, which counts
// them. The other half is Cpace.java; both are tested with the values of the specification.
const (
	cpaceName    = "CPace255"
	cpaceContext = "portolan pairing 1" // what the key is for: no other use can be confused with it. Friends have theirs
	cpacePhone   = "phone"
	cpaceServer  = "server"
)

var (
	fieldPrime = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 255), big.NewInt(19))
	curveA     = big.NewInt(486662)
	legendre   = new(big.Int).Rsh(new(big.Int).Sub(fieldPrime, big.NewInt(1)), 1) // (p-1)/2
)

// joined writes each part after its length, so that no two lists read the same.
func joined(parts ...[]byte) (all []byte) {
	for _, part := range parts {
		for n := len(part); ; n >>= 7 {
			if n < 128 {
				all = append(all, byte(n))
				break
			}
			all = append(all, byte(n&127|128))
		}
		all = append(all, part...)
	}

	return all
}

// cpaceBase is the point of the curve that stands for a code.
func cpaceBase(code, context, session []byte) []byte {
	name := []byte(cpaceName)
	zeros := make([]byte, max(0, sha512.BlockSize-len(joined(code))-len(joined(name))-1))
	sum := sha512.Sum512(joined(name, code, zeros, context, session))
	number := sum[:32]
	number[31] &= 127
	slices.Reverse(number)

	return elligator(new(big.Int).SetBytes(number))
}

// elligator maps a number to a point of the curve, both as X25519 has them.
func elligator(r *big.Int) []byte {
	mod := func(x *big.Int) *big.Int { return x.Mod(x, fieldPrime) }
	below := mod(new(big.Int).Add(big.NewInt(1), new(big.Int).Lsh(new(big.Int).Mul(r, r), 1)))                                // 1 + 2r²
	v := mod(new(big.Int).Mul(new(big.Int).Neg(curveA), new(big.Int).ModInverse(below, fieldPrime)))                          // -A / (1 + 2r²)
	curve := mod(new(big.Int).Mul(v, mod(new(big.Int).Add(new(big.Int).Mul(v, new(big.Int).Add(v, curveA)), big.NewInt(1))))) // v³ + Av² + v
	x := v

	if new(big.Int).Exp(curve, legendre, fieldPrime).Cmp(big.NewInt(1)) != 0 { // not on it: the other one is
		x = mod(new(big.Int).Neg(new(big.Int).Add(v, curveA)))
	}
	point := x.FillBytes(make([]byte, 32))
	slices.Reverse(point)

	return point
}

// cpaceShare is what one side sends.
func cpaceShare(secret, code, context, session []byte) ([]byte, error) {
	return x25519(secret, cpaceBase(code, context, session))
}

func x25519(secret, point []byte) ([]byte, error) {
	private, err := ecdh.X25519().NewPrivateKey(secret)
	if err != nil {
		return nil, err
	}
	public, err := ecdh.X25519().NewPublicKey(point)
	if err != nil {
		return nil, err
	}

	return private.ECDH(public) // refuses the points that would give a known key
}

// cpaceKey is what both sides end up with, the same only if they had the same code.
func cpaceKey(shared, session, share, about, otherShare, otherAbout []byte) []byte {
	sum := sha512.Sum512(append(joined([]byte(cpaceName+"_ISK"), session, shared), joined(share, about, otherShare, otherAbout)...))

	return sum[:]
}

// answerPairing is the part of the one who shows the code: given what the other sent, its own share and the key.
func answerPairing(purpose, code string, session, share []byte) (ours, key []byte, err error) {
	if len(session) != 16 || len(share) != 32 {
		return nil, nil, errors.New("bad share")
	}
	secret := make([]byte, 32)
	rand.Read(secret)
	if ours, err = cpaceShare(secret, []byte(code), []byte(purpose), session); err != nil {
		return nil, nil, err
	}
	shared, err := x25519(secret, share)
	if err != nil {
		return nil, nil, err
	}

	return ours, agreed(purpose, cpaceKey(shared, session, share, []byte(cpacePhone), ours, []byte(cpaceServer))), nil
}

// askPairing is the part of the one who types it. The phones have theirs in Cpace.java; this one is for a server that joins another.
func askPairing(purpose, code string) (session, share []byte, finish func(theirs []byte) ([]byte, error), err error) {
	secret, session := make([]byte, 32), make([]byte, 16)
	rand.Read(secret)
	rand.Read(session)
	if share, err = cpaceShare(secret, []byte(code), []byte(purpose), session); err != nil {
		return nil, nil, nil, err
	}

	return session, share, func(theirs []byte) ([]byte, error) {
		shared, err := x25519(secret, theirs)
		if err != nil {
			return nil, err
		}

		return agreed(purpose, cpaceKey(shared, session, share, []byte(cpacePhone), theirs, []byte(cpaceServer))), nil
	}, nil
}

func agreed(purpose string, key []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(purpose))

	return mac.Sum(nil)
}
