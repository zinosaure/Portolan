package io.github.zinosaure.portolan;

import static org.junit.Assert.assertArrayEquals;
import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertThrows;

import org.junit.Test;

import java.io.IOException;
import java.util.Arrays;

public class CastTest {
    @Test
    public void framesGoBothWays() throws IOException {
        for (int length : new int[]{0, 1, 127, 128, 300, 20000}) {
            String text = "é".repeat(length / 2);
            assertArrayEquals(new String[]{"a", "urn:x", text}, Cast.read(Cast.write("a", "b", "urn:x", text)));
        }
        // As their documentation draws it: version 0, source, destination, namespace, type 0, payload.
        assertEquals("[8, 0, 18, 1, 97, 26, 1, 98, 34, 1, 99, 40, 0, 50, 2, 123, 125]", Arrays.toString(Cast.write("a", "b", "c", "{}")));
    }

    @Test
    public void nonsenseIsRefused() {
        byte[] whole = Cast.write("a", "b", "c", "text");

        for (byte[] bad : new byte[][]{Arrays.copyOf(whole, whole.length - 1), {18, -1, -1, -1, -1, 7}, {13, 0}, {-1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1}}) {
            assertThrows(IOException.class, () -> Cast.read(bad));
        }
    }
}
