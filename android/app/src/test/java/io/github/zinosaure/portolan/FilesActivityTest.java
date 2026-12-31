package io.github.zinosaure.portolan;

import static org.junit.Assert.assertEquals;

import org.junit.Test;

public class FilesActivityTest {
    /** As the server does, see TestProgramWithItsFolder in server/apps_test.go. */
    @Test
    public void folderThatGoesWithAProgram() {
        for (String[] one : new String[][]{{"Tools", "Tools"}, {"Castle/Binaries/Win64", "Castle"}, {"a/b/BIN/x86/x64", "b"}, {"bin/win32", "bin"}, {"a/bin/b", "b"}, {"a/cabin", "cabin"}}) {
            assertEquals(one[1], FilesActivity.wholeFolder(one[0]));
        }
    }
}
