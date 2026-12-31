package io.github.zinosaure.portolan;

import static org.junit.Assert.assertEquals;

import org.junit.Test;

public final class RemoteViewTest {
    /** With Ctrl or Alt held it is a key that is sent, by its name in X11, and some keyboards say Enter as a letter. */
    @Test
    public void lettersThatAreKeys() {
        assertEquals(0xff0d, RemoteView.letter('\n'));
        assertEquals('s', RemoteView.letter('s'));
        assertEquals('é', RemoteView.letter('é'));
    }
}
