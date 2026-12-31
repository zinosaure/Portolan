package io.github.zinosaure.portolan;

import static org.junit.Assert.assertEquals;

import org.junit.Test;

public final class TerminalViewTest {
    /** What is copied may hide what the eye does not see, on a page made for that. */
    @Test
    public void whatIsPasted() {
        assertEquals("ls -l", TerminalView.clean("ls -l\n"));
        assertEquals("cd /tmp\nls", TerminalView.clean("cd /tmp\r\nls\r\n\r\n"));
        assertEquals("a\n\nb", TerminalView.clean("a\r\rb"));
        assertEquals("\tetc\tété 漢", TerminalView.clean("\tetc\tété 漢"));
        assertEquals("ls[201~\nrm", TerminalView.clean("ls\u001b[201~\nrm\u0003\u0007"));
        assertEquals("", TerminalView.clean("\n\n"));
    }
}
