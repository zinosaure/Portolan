package io.github.zinosaure.portolan;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertNull;

import org.json.JSONException;
import org.json.JSONObject;
import org.junit.Test;

public class UpdaterTest {
    private static JSONObject release(String tag, String digest) throws JSONException {
        return new JSONObject("{'tag_name': '" + tag + "', 'assets': [{'name': 'notes.txt', 'digest': 'sha256:00', 'browser_download_url': 'https://x/n'},"
                + "{'name': 'portolan.apk', 'digest': " + digest + ", 'browser_download_url': 'https://x/a'}]}");
    }

    @Test
    public void releaseOfGitHub() throws JSONException {
        Updater.Update found = Updater.published(release("v12.3.4", "'sha256:ab'"));
        assertEquals(new Updater.Update(120304, "12.3.4", "ab", null, "https://x/a"), found);
        assertEquals("https://x/a", found.url());
        assertNull("this very version", Updater.published(release("v" + BuildConfig.VERSION_NAME, "'sha256:ab'")));
        assertNull("an older one", Updater.published(release("v0.0.9", "'sha256:ab'")));
        assertNull("nothing to check it with", Updater.published(release("v12.3.4", "null")));
    }

    @Test(expected = JSONException.class)
    public void notARelease() throws JSONException {
        Updater.published(new JSONObject("{'message': 'Not Found'}"));
    }

    @Test
    public void offerOfAServer() throws JSONException {
        assertNull(Updater.offered(new JSONObject("{'update': {'code': " + BuildConfig.VERSION_CODE + "}}"), null));
        assertNull(Updater.offered(new JSONObject("{}"), null));
        assertEquals("9.9", Updater.offered(new JSONObject("{'update': {'code': 999999, 'name': '9.9', 'sha256': 'ab'}}"), null).name());
    }
}
