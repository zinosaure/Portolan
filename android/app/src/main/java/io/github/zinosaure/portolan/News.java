package io.github.zinosaure.portolan;

import android.util.Log;

import org.json.JSONObject;

/** What there is to learn each time the browser is opened: the ways out that the server has, and whether there is an update. UI thread only. */
final class News {
    private static final String TAG = "PortolanNews";

    private final Browser browser;

    News(Browser browser) {
        this.browser = browser;
    }

    void check() {
        Updater.daily(browser.context, () -> { });
        Server server = new Server(browser.context);

        if (server.paired()) {
            server.<JSONObject>call("home", new JSONObject(), news -> {
                Exits.learn(server, news);
                Updater.learn(Updater.offered(news, server));
            }, error -> Log.i(TAG, error));
        }
    }
}
