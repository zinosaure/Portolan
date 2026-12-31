package io.github.zinosaure.portolan;

import com.wireguard.crypto.Curve25519;

import java.io.ByteArrayOutputStream;
import java.math.BigInteger;
import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.MessageDigest;
import java.util.Arrays;

import javax.crypto.Mac;
import javax.crypto.spec.SecretKeySpec;

/**
 * Turns the six digits shown by a server into a long key, over a network that anyone may read (CPace). The other half, and
 * why it is so, are in server/cpace.go; both are tested with the values of the specification.
 */
final class Cpace {
    private static final BigInteger PRIME = BigInteger.ONE.shiftLeft(255).subtract(BigInteger.valueOf(19));
    private static final BigInteger A = BigInteger.valueOf(486662);
    private static final BigInteger LEGENDRE = PRIME.subtract(BigInteger.ONE).shiftRight(1);
    private static final byte[] NAME = bytes("CPace255"), CONTEXT = bytes("portolan pairing 1");
    private static final int BLOCK = 128; // of SHA-512

    static byte[] bytes(String text) {
        return text.getBytes(StandardCharsets.UTF_8);
    }

    /** Each part after its length, so that no two lists read the same. */
    static byte[] joined(byte[]... parts) {
        ByteArrayOutputStream all = new ByteArrayOutputStream();

        for (byte[] part : parts) {
            int left = part.length;

            while (left > 127) {
                all.write(left & 127 | 128);
                left >>= 7;
            }
            all.write(left);
            all.write(part, 0, part.length);
        }

        return all.toByteArray();
    }

    private static byte[] reversed(byte[] bytes) {
        byte[] other = new byte[bytes.length];

        for (int i = 0; i < bytes.length; i++) {
            other[i] = bytes[bytes.length - 1 - i];
        }

        return other;
    }

    private static byte[] sha512(byte[] text) throws GeneralSecurityException {
        return MessageDigest.getInstance("SHA-512").digest(text);
    }

    /** The point of the curve that stands for a code. */
    static byte[] base(byte[] code, byte[] context, byte[] session) throws GeneralSecurityException {
        byte[] zeros = new byte[Math.max(0, BLOCK - joined(code).length - joined(NAME).length - 1)];
        byte[] number = Arrays.copyOf(sha512(joined(NAME, code, zeros, context, session)), 32);
        number[31] &= 127;

        return elligator(new BigInteger(1, reversed(number)));
    }

    private static byte[] elligator(BigInteger r) {
        BigInteger below = r.multiply(r).shiftLeft(1).add(BigInteger.ONE).mod(PRIME);
        BigInteger v = A.negate().multiply(below.modInverse(PRIME)).mod(PRIME);
        BigInteger curve = v.multiply(v.multiply(v.add(A)).add(BigInteger.ONE)).mod(PRIME);
        BigInteger x = curve.modPow(LEGENDRE, PRIME).equals(BigInteger.ONE) ? v : v.add(A).negate().mod(PRIME);
        byte[] big = x.toByteArray(), point = new byte[32]; // with a zero before it, or shorter
        int length = Math.min(big.length, 32);
        System.arraycopy(big, big.length - length, point, 32 - length, length);

        return reversed(point);
    }

    static byte[] multiply(byte[] secret, byte[] point) throws GeneralSecurityException {
        byte[] result = new byte[32];
        Curve25519.eval(result, 0, secret, point);

        if (Arrays.equals(result, new byte[32])) { // a point chosen for a result known beforehand
            throw new GeneralSecurityException("bad share");
        }

        return result;
    }

    static byte[] key(byte[] shared, byte[] session, byte[] share, byte[] about, byte[] otherShare, byte[] otherAbout) throws GeneralSecurityException {
        byte[] first = joined(bytes("CPace255_ISK"), session, shared), second = joined(share, about, otherShare, otherAbout);
        byte[] all = Arrays.copyOf(first, first.length + second.length);
        System.arraycopy(second, 0, all, first.length, second.length);

        return sha512(all);
    }

    // The phone's part

    private final byte[] secret, session, share;

    Cpace(String code, byte[] secret, byte[] session) throws GeneralSecurityException {
        this.secret = secret;
        this.session = session;
        share = multiply(secret, base(bytes(code), CONTEXT, session));
    }

    byte[] session() {
        return session;
    }

    byte[] share() {
        return share;
    }

    /** The key, the same as the server's only if the code was right. */
    byte[] finish(byte[] server) throws GeneralSecurityException {
        if (server.length != 32) {
            throw new GeneralSecurityException("bad share");
        }
        Mac mac = Mac.getInstance("HmacSHA256");
        mac.init(new SecretKeySpec(key(multiply(secret, server), session, share, bytes("phone"), server, bytes("server")), "HmacSHA256"));

        return mac.doFinal(CONTEXT);
    }
}
