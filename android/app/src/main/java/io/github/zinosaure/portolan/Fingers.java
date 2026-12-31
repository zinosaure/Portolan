package io.github.zinosaure.portolan;

/**
 * Turns fingers into a mouse. A tap clicks, a finger that slides turns the wheel, one that rests then lets go is the other button, and one that rests
 * then slides drags. Two fingers look closer. It knows nothing of Android, so that it is tested.
 *
 * <p>All places are in the picture itself, however close one looks: Android tells a view where the fingers are in the same way.
 */
final class Fingers {
    interface Mouse {
        void tell(int what, int button, float x, float y);
    }

    static final int MOVE = 0, DOWN = 1, UP = 2, BOTH = 3, LEFT = 1, RIGHT = 3; // of a mouse
    private static final float CLOSEST = 4;

    private final Mouse mouse;
    private final float slop, near, notch;
    private final long soon;

    float scale = 1, shiftX, shiftY; // the picture is made larger around its middle, then moved
    private float width, height;

    private float startX, startY, lastX, lastY, turnedX, turnedY, clickedX, clickedY;
    private long landed, clicked;
    private boolean sliding, resting, dragging;

    private float fromX, fromY, middleX, middleY, apart; // of two fingers, on the glass. Apart is 0 until they are measured
    private boolean several, spreading, moved;

    /**
     * Slop: how far a finger moves without meaning to. Near and soon: how far from a tap, and how long after it, another one makes it a double click.
     * Notch: how far a finger slides for the wheel to turn once.
     */
    Fingers(Mouse mouse, float slop, float near, long soon, float notch) {
        this.mouse = mouse;
        this.slop = slop;
        this.near = near;
        this.soon = soon;
        this.notch = notch;
    }

    private void click(int button, float x, float y) {
        mouse.tell(MOVE, 0, x, y);
        mouse.tell(BOTH, button, x, y);
    }

    // One finger

    void down(float x, float y, long now) {
        startX = lastX = x;
        startY = lastY = y;
        landed = now;
        turnedX = turnedY = 0;
        sliding = resting = dragging = several = moved = false;
    }

    /** It has stayed there for a while. Says whether that means something. */
    boolean rest() {
        return resting = !sliding;
    }

    void move(float x, float y) {
        if (several || !sliding && Math.hypot(x - startX, y - startY) * scale < slop) {
            return;
        }

        if (!sliding) {
            sliding = true;
            mouse.tell(MOVE, 0, startX, startY); // the wheel turns what is under the pointer

            if (dragging = resting) {
                mouse.tell(DOWN, LEFT, startX, startY);
            }
        }

        if (dragging) {
            mouse.tell(MOVE, 0, x, y);
        } else {
            turnedX += x - lastX;
            turnedY += y - lastY;

            for (; Math.abs(turnedY) >= notch; turnedY -= Math.copySign(notch, turnedY)) {
                mouse.tell(BOTH, turnedY > 0 ? 4 : 5, startX, startY);
            }

            for (; Math.abs(turnedX) >= notch; turnedX -= Math.copySign(notch, turnedX)) {
                mouse.tell(BOTH, turnedX > 0 ? 6 : 7, startX, startY);
            }
        }
        lastX = x;
        lastY = y;
    }

    /** The last one has left. */
    void up(float x, float y, long now) {
        if (dragging) {
            mouse.tell(UP, LEFT, x, y);
        } else if (several) {
            if (!moved) { // two fingers that only tapped
                click(RIGHT, startX, startY);
            }
        } else if (resting && !sliding) {
            click(RIGHT, startX, startY);
        } else if (!sliding) {
            tap(now);
        }
    }

    /** Programs want both clicks of a double one within a few pixels, and no finger lands twice there: the second goes where the first went. */
    private void tap(long now) {
        if (landed - clicked > soon || Math.hypot(startX - clickedX, startY - clickedY) * scale > near) {
            clickedX = startX;
            clickedY = startY;
        }
        clicked = now;
        click(LEFT, clickedX, clickedY);
    }

    /** Android takes them all back, for a gesture of its own. */
    void cancel() {
        if (dragging) {
            mouse.tell(UP, LEFT, lastX, lastY);
        }
    }

    // Several

    /** Another one lands. A drag goes on under it: it is often the palm. */
    void another() {
        apart = 0;

        if (!dragging) {
            several = true;
            moved |= sliding; // no tap of two fingers begins so
        }
    }

    /** One of several leaves. First: the one that had landed first, from this place. */
    void left(boolean first, float x, float y) {
        apart = 0;

        if (dragging && first) { // the button must not stay down, and the others have nothing to do with it
            dragging = false;
            several = moved = true;
            mouse.tell(UP, LEFT, x, y);
        }
    }

    /** Two of them, wherever they are now. */
    void two(float oneX, float oneY, float otherX, float otherY) {
        if (!several) {
            return;
        }
        // Measured on the glass: their places in the picture change with it, so that it would tremble under fingers that stay still.
        float nowX = glass((oneX + otherX) / 2, width, shiftX), nowY = glass((oneY + otherY) / 2, height, shiftY);
        float now = Math.max(slop, (float) Math.hypot(oneX - otherX, oneY - otherY) * scale), before = scale;

        if (apart == 0) {
            fromX = middleX = nowX;
            fromY = middleY = nowY;
            apart = now;
            spreading = false;
        }

        if (!spreading && Math.abs(now - apart) > 2 * slop) { // less is what they do while they slide together
            spreading = true;
            apart = now;
        }
        moved |= spreading || Math.hypot(nowX - fromX, nowY - fromY) > slop;

        if (spreading) {
            scale = Math.max(1, Math.min(CLOSEST, scale * now / apart));
            apart = now;
        }
        // What was under them stays under them.
        shiftX = within(nowX - width / 2 - (middleX - width / 2 - shiftX) * scale / before, width);
        shiftY = within(nowY - height / 2 - (middleY - height / 2 - shiftY) * scale / before, height);
        middleX = nowX;
        middleY = nowY;
    }

    // The picture

    /** The keyboard has come, or the phone was turned. */
    void size(float width, float height) {
        this.width = width;
        this.height = height;
        shiftX = within(shiftX, width);
        shiftY = within(shiftY, height);
    }

    private float glass(float place, float size, float shift) {
        return size / 2 + (place - size / 2) * scale + shift;
    }

    /** Its edges never come inside those of the screen: beyond them all is black. */
    private float within(float shift, float size) {
        float room = size * (scale - 1) / 2;

        return Math.max(-room, Math.min(room, shift));
    }
}
