package io.github.zinosaure.portolan;

import static org.junit.Assert.assertArrayEquals;
import static org.junit.Assert.assertThrows;

import org.junit.Test;

import java.math.BigInteger;
import java.security.GeneralSecurityException;
import java.util.Arrays;

/** The values of draft-irtf-cfrg-cpace, appendix B.1, as in server/cpace_test.go. */
public final class CpaceTest {
    private static byte[] unhex(String text) {
        byte[] raw = new BigInteger("01" + text, 16).toByteArray();

        return Arrays.copyOfRange(raw, 1, raw.length);
    }

    private final byte[] code = Cpace.bytes("Password"), context = Cpace.bytes("\u000bA_initiator\u000bB_responder");
    private final byte[] session = unhex("7e4b4791d6a8ef019b936c79fb7f2c57");
    private final byte[] first = unhex("21b4f4bd9e64ed355c3eb676a28ebedaf6d8f17bdc365995b319097153044080");
    private final byte[] second = unhex("848b0779ff415f0af4ea14df9dd1d3c29ac41d836c7808896c4eba19c51ac40a");
    private final byte[] ya = unhex("1d13c89278cdadd826f6d8d7f887701430f8380ddc17611cdd6dc989ce0c9f32");
    private final byte[] yb = unhex("248cccf6d5cdc3646f0ad593f9e6cef4e69d4945f8372e623512ecea32185623");
    private final byte[] shared = unhex("5b067effbdc0b2a0e1d907b21ebb25cfedb96a852179a847c37e43ee71322c6b");

    @Test
    public void followsTheSpecification() throws GeneralSecurityException {
        byte[] base = Cpace.base(code, context, session);
        assertArrayEquals(unhex("d04bf6d41f6a289632a2e929fa29bebd51092512a7829fdde7d314b62f05a73f"), base);
        assertArrayEquals(ya, Cpace.multiply(first, base));
        assertArrayEquals(yb, Cpace.multiply(second, base));
        assertArrayEquals(shared, Cpace.multiply(first, yb));
        assertArrayEquals(shared, Cpace.multiply(second, ya));
        assertArrayEquals(unhex("6e19b875f7a561d6b3ca3dbb9ef42ac55de3e717881018204b8922b4d5e53bb2aa82c300bea7b65d2b671da71922ddf6472301b79bc270adfa8bf413285f2263"),
                Cpace.key(shared, session, ya, Cpace.bytes("ADa"), yb, Cpace.bytes("ADb")));
    }

    @Test
    public void refusesPointsThatGiveAwayTheKey() throws GeneralSecurityException {
        Cpace phone = new Cpace("123456", first, session);

        for (String point : new String[]{"0000000000000000000000000000000000000000000000000000000000000000",
                "0100000000000000000000000000000000000000000000000000000000000000", "ecffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff7f",
                "e0eb7a7c3b41b8ae1656e3faf19fc46ada098deb9c32b1fd866205165f49b800"}) {
            assertThrows(point, GeneralSecurityException.class, () -> phone.finish(unhex(point)));
        }
    }

    @Test
    public void writesLengths() {
        assertArrayEquals(unhex("000431323334"), Cpace.joined(new byte[0], Cpace.bytes("1234")));
        assertArrayEquals(unhex("8001"), Arrays.copyOf(Cpace.joined(new byte[128]), 2));
    }
}
