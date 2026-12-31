package io.github.zinosaure.portolan;

import android.util.Log;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;
import org.mozilla.geckoview.GeckoResult;
import org.mozilla.geckoview.GeckoRuntime;
import org.mozilla.geckoview.WebExtension;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.function.Consumer;

/** Asks the built-in extension for the headers, cookies included, that Gecko sent for an address. UI thread only. */
final class Bridge implements WebExtension.MessageDelegate, WebExtension.PortDelegate {
    private static final String TAG = "PortolanBridge";

    private final Map<Integer, Consumer<JSONObject>> waiting = new HashMap<>();
    private Browser browser;
    private WebExtension extension; // null until installed
    private WebExtension.Port port;
    private int nextId;

    void install(Browser browser, GeckoRuntime runtime) {
        this.browser = browser;
        runtime.getWebExtensionController()
                .ensureBuiltIn("resource://android/assets/bridge/", "bridge@portolan")
                .accept(extension -> {
                            extension.setMessageDelegate(this, "bridge");
                            this.extension = extension;

                            for (Tab tab : browser.tabs()) {
                                attach(tab);
                            }
                            runtime.getWebExtensionController().setAllowedInPrivateBrowsing(extension, true);
                        },
                        error -> Log.e(TAG, "extension not installed", error));
    }

    /** Lets the script inside its pages say which videos they play. */
    void attach(Tab tab) {
        if (extension != null) {
            tab.session.getWebExtensionController().setMessageDelegate(extension, this, "page");
        }
    }

    @Override
    public GeckoResult<Object> onMessage(String from, Object message, WebExtension.MessageSender sender) {
        if (from.equals("bridge")) {
            return proxy(message);
        }
        Tab tab = sender.session == null ? null : browser.find(sender.session);

        if (tab == null || !(message instanceof JSONObject said)) {
            return null;
        }

        if (said.has("videos")) {
            tab.videos = Video.all(said.optString("videos"));

            if (tab.videos.isEmpty()) {
                tab.locked = false; // another page
                tab.lengths.clear();
                tab.files = "[]";
            }
        }

        if (said.has("files")) {
            tab.files = said.optString("files");

            return null;
        }

        if (said.has("walked")) {
            tab.walker.accept(said);

            return null;
        }

        if (said.has("icon")) {
            browser.favicons.learn(tab, said.optString("icon"));

            return null;
        }

        if (said.has("act")) {
            if (browser.ui() != null) {
                browser.ui().watch(tab, said);
            }

            return null;
        }

        if (said.optBoolean("protected")) {
            tab.locked = true;
        }

        if (said.optBoolean("playing")) {
            String source = said.optString("src");

            if (said.optDouble("seconds", 0) > 0) {
                tab.lengths.put(source, said.optDouble("seconds"));
            }
            boolean list = source.matches("(?i)https?://[^?#]+\\.m3u8([?#].*)?");

            if (list && tab.videos.stream().noneMatch(video -> video.url().equals(source))) {
                List<Video> more = new ArrayList<>(tab.videos);
                more.add(0, new Video(source, said.optString("page"), true, false, 0, "", 0, false));
                tab.videos = more;
            }
        }
        browser.changed(tab);

        return null;
    }

    /** The proxy of a server wants to know who one is. No answer: the page fails, and goes nowhere else. */
    private GeckoResult<Object> proxy(Object message) {
        if (!(message instanceof JSONObject said) || !said.has("host")) {
            return null;
        }
        GeckoResult<Object> answer = new GeckoResult<>();
        browser.exits.show(said.optBoolean("again"), pass -> {
            boolean ours = pass != null && pass.host().equals(said.optString("host")) && pass.port() == said.optInt("port");

            try {
                // As text: GeckoView does not carry an object back.
                answer.complete(ours ? new JSONObject().put("username", pass.user()).put("password", pass.password()).toString() : "");
            } catch (JSONException e) {
                throw new IllegalStateException(e);
            }
        });

        return answer;
    }

    /** Has this page read the folders below it. It tells how far it is, then what it found. An empty list stops it. */
    void walk(Tab tab, JSONArray folders, Consumer<JSONObject> walker) {
        read(tab, folders, false, walker);
    }

    /** Has this page ask its site what the links are that do not say it. It is stopped in the same way. */
    void probe(Tab tab, Consumer<JSONObject> walker) {
        read(tab, new JSONArray(), true, walker);
    }

    private void read(Tab tab, JSONArray folders, boolean probe, Consumer<JSONObject> walker) {
        tab.walker = walker;

        if (port == null) {
            return;
        }

        try {
            port.postMessage(new JSONObject().put("walk", folders.toString()).put("probe", probe).put("page", tab.url).put("secret", tab.secret));
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
    }

    /** Answers with the {method, headers} Gecko sent for this address, or null when it is unknown. */
    void sent(String url, Consumer<JSONObject> answer) {
        ask(new JSONObject(), url, answer);
    }

    /** Answers with what Gecko would send if this link were opened from that page. */
    void wouldSend(String url, String page, boolean secret, boolean video, Consumer<JSONObject> answer) {
        try {
            ask(new JSONObject().put("link", true).put("page", page).put("secret", secret).put("video", video), url, answer);
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
    }

    private void ask(JSONObject question, String url, Consumer<JSONObject> answer) {
        if (port == null) {
            answer.accept(null);

            return;
        }
        int id = nextId++;
        waiting.put(id, answer);

        try {
            port.postMessage(question.put("id", id).put("url", url));
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
    }

    @Override
    public void onConnect(WebExtension.Port connected) {
        port = connected;
        port.setDelegate(this);
        Log.i(TAG, "connected");
    }

    @Override
    public void onPortMessage(Object message, WebExtension.Port from) {
        JSONObject json = (JSONObject) message;
        Consumer<JSONObject> answer = waiting.remove(json.optInt("id", -1));

        if (answer == null) {
            return;
        }
        String request = json.optString("request");

        try {
            answer.accept(request.isEmpty() ? null : new JSONObject(request));
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
    }

    @Override
    public void onDisconnect(WebExtension.Port gone) {
        if (gone != port) {
            return;
        }
        port = null;
        waiting.values().forEach(answer -> answer.accept(null));
        waiting.clear();
    }
}
