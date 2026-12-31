package io.github.zinosaure.portolan;

import static org.junit.Assert.assertEquals;

import org.junit.Test;

public final class CommandsTest {
    @Test
    public void whatShowsOfACommand() {
        assertEquals("cd /srv", new Commands.Command("", "\n  \n  cd /srv\nls", true).start());
        assertEquals("", new Commands.Command("empty", " \n ", true).start());
    }
}
