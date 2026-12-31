package io.github.zinosaure.portolan;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertTrue;

import org.junit.Test;

import java.util.ArrayList;
import java.util.List;

public final class FingersTest {
    private static final float WIDE = 1000, HIGH = 2000, SLOP = 20;
    private static final String[] WHAT = {"move", "down", "up", "click"};

    private final List<String> told = new ArrayList<>();
    private final Fingers fingers = new Fingers((what, button, x, y) ->
            told.add(WHAT[what] + (button == 0 ? "" : " " + button) + " " + Math.round(x) + "," + Math.round(y)), SLOP, 60, 300, 50);

    /** What the application has been told since the last time. */
    private void told(String... wanted) {
        assertEquals(List.of(wanted), told);
        told.clear();
    }

    private void tap(float x, float y, long at) {
        fingers.down(x, y, at);
        fingers.move(x + 3, y - 2);
        fingers.up(x + 3, y - 2, at + 80);
    }

    @Test
    public void oneFinger() {
        tap(100, 200, 1000);
        told("move 100,200", "click 1 100,200");
        fingers.down(100, 200, 5000);
        assertTrue(fingers.rest());
        fingers.up(104, 200, 5900);
        told("move 100,200", "click 3 100,200");
        fingers.down(100, 900, 9000);
        fingers.move(100, 870);
        assertFalse(fingers.rest()); // too late: it slides
        fingers.move(100, 790);
        fingers.move(160, 790);
        fingers.up(160, 790, 9900);
        told("move 100,900", "click 5 100,900", "click 5 100,900", "click 6 100,900");
        fingers.down(100, 900, 20_000);
        fingers.rest();
        fingers.move(300, 900);
        fingers.move(400, 950);
        fingers.up(400, 950, 21_000);
        told("move 100,900", "down 1 100,900", "move 300,900", "move 400,950", "up 1 400,950");
        fingers.down(100, 900, 30_000);
        fingers.rest();
        fingers.move(300, 900);
        fingers.cancel();
        told("move 100,900", "down 1 100,900", "move 300,900", "up 1 300,900");
    }

    /** Two clicks of a double one have to be at the same place, and those of two things near each other at theirs. */
    @Test
    public void twoQuickTapsAreADoubleClick() {
        fingers.size(WIDE, HIGH);
        tap(500, 500, 1000);
        tap(530, 520, 1200);
        tap(480, 510, 1400); // three choose a line, in many programs
        told("move 500,500", "click 1 500,500", "move 500,500", "click 1 500,500", "move 500,500", "click 1 500,500");
        tap(570, 500, 1600); // something else
        told("move 570,500", "click 1 570,500");
        tap(580, 500, 2400); // the same finger, later
        told("move 580,500", "click 1 580,500");
        look(4, 500, 1000);
        told.clear();
        tap(540, 500, 5000);
        tap(560, 500, 5200); // four times as far for the finger
        told("move 540,500", "click 1 540,500", "move 560,500", "click 1 560,500");
    }

    /** The button would stay down for the application, which goes on dragging with each finger that comes after. */
    @Test
    public void aDragGoesOnUnderThePalm() {
        fingers.down(100, 100, 1000);
        fingers.rest();
        fingers.move(200, 100);
        fingers.another();
        fingers.two(300, 100, 900, 1800);
        fingers.move(300, 100);
        fingers.left(false, 300, 100);
        fingers.move(400, 100);
        fingers.up(400, 100, 3000);
        told("move 100,100", "down 1 100,100", "move 200,100", "move 300,100", "move 400,100", "up 1 400,100");
        assertEquals(1, fingers.scale, 0);

        fingers.down(100, 100, 5000);
        fingers.rest();
        fingers.move(200, 100);
        fingers.another();
        fingers.left(true, 250, 100); // the palm is still there
        fingers.move(900, 1800);
        fingers.up(900, 1800, 7000);
        told("move 100,100", "down 1 100,100", "move 200,100", "up 1 250,100");
    }

    @Test
    public void twoFingersThatTap() {
        fingers.size(WIDE, HIGH);
        fingers.down(100, 200, 1000);
        fingers.another();
        fingers.two(100, 200, 500, 200);
        fingers.two(105, 195, 496, 204);
        fingers.left(true, 105, 195);
        fingers.move(496, 204);
        fingers.up(496, 204, 1200);
        told("move 100,200", "click 3 100,200");
        fingers.down(100, 900, 5000);
        fingers.move(100, 850); // the wheel turned: the finger that joins it does not ask for the other button
        fingers.another();
        fingers.two(100, 850, 500, 850);
        fingers.left(false, 100, 850);
        fingers.up(100, 850, 5400);
        told("move 100,900", "click 5 100,900");
    }

    /** Where Android says that a finger is: in the picture, which is enlarged and moved at that time. */
    private float inside(float glass, float size, float shift) {
        return (glass - size / 2 - shift) / fingers.scale + size / 2;
    }

    private void two(float oneX, float oneY, float otherX, float otherY) {
        fingers.two(inside(oneX, WIDE, fingers.shiftX), inside(oneY, HIGH, fingers.shiftY), inside(otherX, WIDE, fingers.shiftX), inside(otherY, HIGH, fingers.shiftY));
    }

    /** Closer, by that much at least, around a place of the screen. */
    private void look(float closer, float x, float y) {
        fingers.down(inside(x, WIDE, fingers.shiftX), inside(y, HIGH, fingers.shiftY), 0);
        fingers.another();

        for (float apart = 100; apart <= 100 * closer + 3 * SLOP * closer; apart++) {
            two(x - apart / 2, y, x + apart / 2, y);
        }
        fingers.left(false, 0, 0);
        fingers.up(0, 0, 100);
    }

    /** The picture follows two fingers without trembling, and what is under them stays there. */
    @Test
    public void twoFingersLookCloser() {
        fingers.size(WIDE, HIGH);
        fingers.down(500, 1200, 1000);
        fingers.another();

        for (float apart = 200; apart <= 600; apart += 3) { // three times wider
            float before = fingers.scale;
            two(620 - apart / 2, 1200, 620 + apart / 2, 1200);
            assertTrue("smaller at " + apart, fingers.scale >= before);
            assertEquals(620, inside(620, WIDE, fingers.shiftX), 0.5f);
            assertEquals(1200, inside(1200, HIGH, fingers.shiftY), 0.5f);
        }
        assertEquals(2.5, fingers.scale, 0.05);
        float scale = fingers.scale, x = fingers.shiftX, y = fingers.shiftY;

        for (int i = 0; i < 20; i++) { // they rest
            two(320, 1200, 920, 1200);
        }
        assertEquals(scale, fingers.scale, 0.02);
        assertEquals(x, fingers.shiftX, 5);
        assertEquals(y, fingers.shiftY, 5);
        float left = inside(320, WIDE, fingers.shiftX);
        two(280, 1230, 880, 1230); // they slide together
        assertEquals(left, inside(280, WIDE, fingers.shiftX), 0.5f);

        for (float apart = 600; apart >= 100; apart -= 3) {
            two(580 - apart / 2, 1230, 580 + apart / 2, 1230);
        }
        assertEquals(1, fingers.scale, 0);
        assertEquals(0, fingers.shiftX, 0);
        fingers.up(500, 1200, 3000);
        told();
    }

    /** A third finger, or one that leaves, does not make the picture jump. */
    @Test
    public void otherFingersCome() {
        fingers.size(WIDE, HIGH);
        look(3, 500, 1000);
        float scale = fingers.scale, x = fingers.shiftX;
        fingers.down(500, 1000, 5000);
        fingers.another();
        two(300, 1000, 700, 1000);
        fingers.another();
        two(300, 1000, 350, 1000);
        fingers.left(true, 0, 0);
        two(350, 1000, 700, 1000);
        assertEquals(scale, fingers.scale, 0);
        assertEquals(x, fingers.shiftX, 0.5f);
    }

    /** With the keyboard open, or once the phone is turned, there is no black beside what was looked at closely. */
    @Test
    public void thePictureEndsAtTheEdges() {
        fingers.size(WIDE, HIGH);
        look(4, 980, 1980); // the corner

        for (float[] size : new float[][]{{WIDE, 1300}, {HIGH, 900}, {WIDE, HIGH}}) {
            fingers.size(size[0], size[1]);
            assertTrue(fingers.scale > 3);
            assertTrue(size[0] / 2 * (1 + fingers.scale) + fingers.shiftX >= size[0] - 0.5f);
            assertTrue(size[1] / 2 * (1 + fingers.scale) + fingers.shiftY >= size[1] - 0.5f);
            assertTrue(size[0] / 2 * (1 - fingers.scale) + fingers.shiftX <= 0.5f);
            assertTrue(size[1] / 2 * (1 - fingers.scale) + fingers.shiftY <= 0.5f);
        }
    }
}
