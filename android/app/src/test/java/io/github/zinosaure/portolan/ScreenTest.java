package io.github.zinosaure.portolan;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertTrue;

import org.junit.Test;

import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.util.Random;

public class ScreenTest {
    private final StringBuilder said = new StringBuilder();

    private Screen screen(int width, int height) {
        return new Screen(width, height, new Screen.Host() {
            @Override
            public void reply(String text) {
                said.append(text);
            }

            @Override
            public void title(String title) {
                said.append("title ").append(title);
            }

            @Override
            public void bell() {
                said.append("bell");
            }
        });
    }

    private static byte[] resource(String name) throws IOException {
        try (InputStream in = ScreenTest.class.getResourceAsStream("/terminal/" + name)) {
            return in.readAllBytes();
        }
    }

    /** Recorded from real programs. What is expected was checked against tmux, screen by screen. */
    @Test
    public void realPrograms() throws IOException {
        for (String name : new String[]{"vim", "tmux", "wrap"}) {
            for (int step : new int[]{1, 7, 100_000}) { // however it is cut on the way
                Screen screen = screen(100, 30);
                byte[] all = resource(name + ".in");

                for (int i = 0; i < all.length; i += step) {
                    screen.write(all, i, Math.min(step, all.length - i));
                }
                assertEquals(name, new String(resource(name + ".txt"), StandardCharsets.UTF_8), screen.text() + "cursor " + screen.x + " " + screen.y + "\n");
            }
        }
    }

    @Test
    public void questionsAreAnswered() {
        Screen screen = screen(20, 5);
        screen.write("ab\u001b[6n\u001b[5n\u001b[c\u001b[?2004h\u001b[?2004$p\u001b[?9999$p\u001b[18t\u001b]0;ti\u0001tle\u0007\u001b]52;c;c2VjcmV0\u0007\u0007");
        assertEquals("\u001b[1;3R\u001b[0n\u001b[?62;22c\u001b[?2004;1$y\u001b[?9999;0$y\u001b[8;5;20ttitle titlebell", said.toString());
        assertTrue(screen.brackets);
    }

    @Test
    public void colours() {
        Screen screen = screen(20, 3);
        screen.write("\u001b[1;31ma\u001b[0;38;5;200mb\u001b[48;2;1;2;3mc\u001b[38:2::9:8:7md\u001b[4:3;95me\u001b[4:0;39;49mf");
        Screen.Row row = screen.row(0);
        assertEquals(1, Screen.ink(row.look[0]));
        assertTrue((row.look[0] & Screen.BOLD) != 0);
        assertEquals(200, Screen.ink(row.look[1]));
        assertEquals(Screen.WIDE | 0x010203, Screen.paper(row.look[2]));
        assertEquals(Screen.WIDE | 0x090807, Screen.ink(row.look[3]));
        assertEquals(13, Screen.ink(row.look[4]));
        assertTrue((row.look[4] & Screen.UNDERLINE) != 0);
        assertEquals(Screen.PLAIN, row.look[5]);
    }

    @Test
    public void anotherWidthFoldsTheLinesAgain() {
        Screen screen = screen(10, 4);
        screen.write("0123456789abcdefghij漢x\r\nshort\r\n$ cd");
        assertEquals("abcdefghij\n漢x\nshort\n$ cd\n", screen.text());
        screen.resize(30, 4);
        assertEquals("0123456789abcdefghij漢x\nshort\n$ cd\n\n", screen.text());
        assertEquals("4 2", screen.x + " " + screen.y);
        screen.resize(7, 3);
        assertEquals("0123456\n789abcd\nefghij\n漢x\nshort\n$ cd\n", history(screen) + screen.text());
        assertEquals("4 2", screen.x + " " + screen.y);
        screen.resize(10, 4);
        assertEquals("0123456789\nabcdefghij\n漢x\nshort\n$ cd\n", history(screen) + screen.text());
        // What is copied has the lines of the program, not those of the screen.
        assertEquals("0123456789abcdefghij漢x\nshort", screen.text(-1, 0, 2, 10));
    }

    private static String history(Screen screen) {
        StringBuilder out = new StringBuilder();

        for (Screen.Row row : screen.history) {
            out.append(row.text(0, row.end())).append('\n');
        }

        return out.toString();
    }

    @Test
    public void whatWentByIsKept() {
        Screen screen = screen(10, 3);

        for (int i = 0; i < 9000; i++) {
            screen.write(i + "\r\n");
        }
        assertTrue(screen.history.size() >= 5000 && screen.history.size() <= 5500);
        assertEquals("8997", screen.row(-1).text(0, 4));
        screen.write("\u001b[?1049h\u001b[Hwhole\r\n\n\n\n\u001b[?1049l");
        assertEquals("8998\n8999\n\n", screen.text());
        assertFalse(screen.whole());
    }

    /** Whatever comes, it goes on: a file that is no text, a program gone mad, a line that was cut. */
    @Test
    public void nonsense() {
        Random random = new Random(7);
        String likely = "\u001b\u001b\u001b[[[]?;:0123456789ABCDHJKLMPSTXZbcdfghlmnrsu@`!$ '\"#(<=>\n\r\t\bé漢́";

        for (int round = 0; round < 300; round++) {
            Screen screen = screen(1 + random.nextInt(40), 1 + random.nextInt(12));

            for (int i = 0; i < 60; i++) {
                StringBuilder text = new StringBuilder();

                for (int j = 0; j < 40; j++) {
                    text.append(random.nextInt(8) == 0 ? (char) random.nextInt(256) : likely.charAt(random.nextInt(likely.length())));
                }
                screen.write(text.toString());

                if (random.nextInt(10) == 0) {
                    screen.resize(1 + random.nextInt(60), 1 + random.nextInt(20));
                }
                assertTrue(screen.x >= 0 && screen.x < screen.width && screen.y >= 0 && screen.y < screen.height);
                screen.text();
            }
        }
    }
}
