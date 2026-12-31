package io.github.zinosaure.portolan;

import android.content.Context;
import android.graphics.Bitmap;
import android.net.Uri;
import android.os.SystemClock;
import android.text.TextUtils;

import org.json.JSONException;
import org.json.JSONObject;
import org.mozilla.geckoview.AllowOrDeny;
import org.mozilla.geckoview.GeckoResult;
import org.mozilla.geckoview.GeckoSession;
import org.mozilla.geckoview.GeckoSessionSettings;
import org.mozilla.geckoview.MediaSession;
import org.mozilla.geckoview.WebExtension;
import org.mozilla.geckoview.WebRequestError;
import org.mozilla.geckoview.WebResponse;

import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.Consumer;
import java.util.stream.Collectors;

/** One tab: a Gecko session, and what the interface shows of it. */
final class Tab implements GeckoSession.ContentDelegate, GeckoSession.NavigationDelegate, GeckoSession.ProgressDelegate,
        GeckoSession.HistoryDelegate, GeckoSession.PermissionDelegate, MediaSession.Delegate {
    private static final Set<String> OWN_SCHEMES =
            Set.of("http", "https", "about", "data", "blob", "javascript", "moz-extension", "view-source", "resource");

    final GeckoSession session;
    final boolean secret;
    final Browser browser;
    String url = "", title = "";
    int progress = 100;
    boolean canGoBack, canGoForward, desktop;
    Tab opener;
    WebExtension.Action adBlock;
    List<Video> videos = List.of(); // found in the page
    final Map<String, Double> lengths = new HashMap<>(); // of the files it played, by address: only the player knows
    boolean locked; // under a digital lock
    String files = "[]"; // the page links to, as it told them
    Consumer<JSONObject> walker = said -> { }; // waits for what is in the folders of that page
    MediaSession media; // null when nothing plays or could go on
    boolean playing;
    // What it says of what it plays, for the media of Android. Positioned: when it said where it is
    String playedTitle = "", playedBy = "";
    Bitmap artwork;
    double duration, position, rate = 1;
    long features, positioned;
    private GeckoSession.SessionState state;
    private boolean geckoOpensIt; // Gecko opens by itself the sessions it asked for

    Tab(Browser browser, boolean secret, boolean geckoOpensIt) {
        this.browser = browser;
        this.secret = secret;
        this.geckoOpensIt = geckoOpensIt;
        session = new GeckoSession(new GeckoSessionSettings.Builder().usePrivateMode(secret).build());
        session.setContentDelegate(this);
        session.setNavigationDelegate(this);
        session.setProgressDelegate(this);
        session.setPermissionDelegate(this);
        session.setMediaSessionDelegate(this);

        if (!secret) {
            session.setHistoryDelegate(this);
        }
        session.setPromptDelegate(new Prompts(browser));
    }

    /** What the page plays, each with how long it lasts when that is known. */
    List<Video> found() {
        return videos.stream().map(one -> one.seconds() == 0 && lengths.containsKey(one.url()) ? one.lasting(lengths.get(one.url())) : one).collect(Collectors.toList());
    }

    static Tab restore(Browser browser, JSONObject saved) {
        Tab tab = new Tab(browser, false, false);
        tab.url = saved.optString("url");
        tab.title = saved.optString("title");
        tab.state = saved.has("state") ? GeckoSession.SessionState.fromString(saved.optString("state")) : null;

        return tab;
    }

    JSONObject save() throws JSONException {
        return new JSONObject().put("url", url).put("title", title).putOpt("state", state == null ? null : state.toString());
    }

    /** Restored tabs only load once shown, and Android may have killed the others meanwhile. None before the way out is chosen. */
    void wake() {
        if (session.isOpen() || geckoOpensIt || !browser.exits.open()) {
            return;
        }
        session.open(browser.runtime);

        if (state != null) {
            session.restoreState(state);
        } else if (!url.isEmpty()) {
            session.loadUri(url);
        }
    }

    /** Until it is shown again. */
    void sleep() {
        geckoOpensIt = false;

        if (session.isOpen()) {
            silent();
            session.close();
        }
    }

    void load(String address) {
        url = address;
        state = null;

        if (session.isOpen()) {
            session.loadUri(address);
        } else {
            wake();
        }
    }

    void setDesktop(boolean on) {
        desktop = on;
        GeckoSessionSettings settings = session.getSettings();
        settings.setUserAgentMode(on ? GeckoSessionSettings.USER_AGENT_MODE_DESKTOP : GeckoSessionSettings.USER_AGENT_MODE_MOBILE);
        settings.setViewportMode(on ? GeckoSessionSettings.VIEWPORT_MODE_DESKTOP : GeckoSessionSettings.VIEWPORT_MODE_MOBILE);
        session.reload();
    }

    String label(Context context) {
        if (!title.isEmpty()) {
            return title;
        }

        return url.isEmpty() ? context.getString(R.string.new_tab) : url;
    }

    // What the page contains

    @Override
    public void onTitleChange(GeckoSession from, String text) {
        title = text == null ? "" : text;

        if (!secret && !title.isEmpty()) {
            browser.inBackground(() -> browser.library.title(url, title));
        }
        browser.changed(this);
    }

    @Override
    public void onCloseRequest(GeckoSession from) {
        browser.close(this);
    }

    @Override
    public void onFullScreen(GeckoSession from, boolean full) {
        if (browser.ui() != null) {
            browser.ui().fullScreen(full);
        }
    }

    @Override
    public void onContextMenu(GeckoSession from, int x, int y, ContextElement element) {
        if (browser.ui() != null) {
            browser.ui().contextMenu(this, element);
        }
    }

    @Override
    public void onExternalResponse(GeckoSession from, WebResponse response) {
        if (browser.ui() != null) {
            browser.ui().download(response);
        }
        // A tab opened only for this download has nothing to show.
        if (opener != null && url.isEmpty()) {
            browser.close(this);
        }
    }

    @Override
    public void onCrash(GeckoSession from) {
        gone();
    }

    @Override
    public void onKill(GeckoSession from) {
        gone();
    }

    private void gone() {
        geckoOpensIt = false;

        if (browser.current() == this && browser.ui() != null) {
            wake();
        }
    }

    // Where it goes

    @Override
    public void onLocationChange(GeckoSession from, String address, List<ContentPermission> permissions, Boolean userGesture) {
        if (address.equals("about:blank") && opener != null) {
            return; // before the real address of a new tab
        }
        url = address;
        browser.changed(this);
    }

    @Override
    public void onCanGoBack(GeckoSession from, boolean can) {
        canGoBack = can;
    }

    @Override
    public void onCanGoForward(GeckoSession from, boolean can) {
        canGoForward = can;
    }

    @Override
    public GeckoResult<GeckoSession> onNewSession(GeckoSession from, String address) {
        GeckoSession opened = browser.openForGecko(secret);
        browser.find(opened).opener = this;

        return GeckoResult.fromValue(opened);
    }

    @Override
    public GeckoResult<AllowOrDeny> onLoadRequest(GeckoSession from, LoadRequest request) {
        String scheme = Uri.parse(request.uri).normalizeScheme().getScheme();

        if (scheme == null || OWN_SCHEMES.contains(scheme)) {
            return GeckoResult.allow();
        }

        if (request.hasUserGesture && browser.ui() != null) {
            browser.ui().openElsewhere(this, request.uri);
        }

        return GeckoResult.deny();
    }

    @Override
    public GeckoResult<String> onLoadError(GeckoSession from, String address, WebRequestError error) {
        int reason = switch (error.category) {
            case WebRequestError.ERROR_CATEGORY_SECURITY -> R.string.error_security;
            case WebRequestError.ERROR_CATEGORY_SAFEBROWSING -> R.string.error_dangerous;
            default -> error.code == WebRequestError.ERROR_UNKNOWN_HOST ? R.string.error_host : R.string.error_network;
        };
        String page = "<!DOCTYPE html><meta charset=utf-8><meta name=viewport content='width=device-width'>"
                + "<style>:root{color-scheme:light dark}body{font:17px sans-serif;padding:15vh 8vw}small{word-break:break-all;opacity:.6}</style>"
                + "<h2>" + browser.context.getString(R.string.error_title) + "</h2><p>" + browser.context.getString(reason)
                + "<p><small>" + TextUtils.htmlEncode(address == null ? "" : address) + "</small>";

        return GeckoResult.fromValue("data:text/html;charset=utf-8," + Uri.encode(page));
    }

    // How far it is

    @Override
    public void onPageStart(GeckoSession from, String address) {
        progress = 5;
        browser.changed(this);
    }

    @Override
    public void onProgressChange(GeckoSession from, int percent) {
        progress = percent;
        browser.changed(this);
    }

    @Override
    public void onPageStop(GeckoSession from, boolean success) {
        progress = 100;
        browser.changed(this);
    }

    @Override
    public void onSessionStateChange(GeckoSession from, GeckoSession.SessionState latest) {
        state = latest;
    }

    // History

    @Override
    public GeckoResult<Boolean> onVisited(GeckoSession from, String address, String previous, int flags) {
        int unwanted = VISIT_REDIRECT_SOURCE | VISIT_REDIRECT_SOURCE_PERMANENT | VISIT_UNRECOVERABLE_ERROR;

        if ((flags & VISIT_TOP_LEVEL) == 0 || (flags & unwanted) != 0) {
            return GeckoResult.fromValue(false);
        }
        browser.inBackground(() -> browser.library.visit(address));

        return GeckoResult.fromValue(true);
    }

    @Override
    public GeckoResult<boolean[]> getVisited(GeckoSession from, String[] addresses) {
        GeckoResult<boolean[]> result = new GeckoResult<>();
        browser.inBackground(() -> {
            boolean[] visited = new boolean[addresses.length];

            for (int i = 0; i < visited.length; i++) {
                visited[i] = browser.library.has(Library.HISTORY, addresses[i]);
            }
            result.complete(visited);
        });

        return result;
    }

    // Media

    @Override
    public void onActivated(GeckoSession from, MediaSession session) {
        media = session;
    }

    @Override
    public void onDeactivated(GeckoSession from, MediaSession session) {
        silent();
    }

    /** Nothing to play any more, or the tab is closed. */
    void silent() {
        media = null;
        artwork = null;
        playedTitle = playedBy = "";
        duration = position = 0;
        positioned = features = 0;
        playing(false);
    }

    @Override
    public void onPlay(GeckoSession from, MediaSession session) {
        playing(true);
    }

    @Override
    public void onPause(GeckoSession from, MediaSession session) {
        playing(false);
    }

    @Override
    public void onStop(GeckoSession from, MediaSession session) {
        playing(false);
    }

    private void playing(boolean now) {
        if (playing != now && positioned > 0) { // where it is by now: the page does not always say
            position += playing ? rate * (SystemClock.elapsedRealtime() - positioned) / 1000 : 0;
            positioned = SystemClock.elapsedRealtime();
        }
        playing = now;
        browser.changed(this);
        WebPlayback.changed(browser.context, this);
    }

    @Override
    public void onMetadata(GeckoSession from, MediaSession session, MediaSession.Metadata about) {
        playedTitle = about.title == null ? "" : about.title;
        playedBy = about.artist == null ? "" : about.artist;
        artwork = null;

        if (about.artwork != null) {
            about.artwork.getBitmap(512).accept(picture -> {
                artwork = picture;
                WebPlayback.changed(browser.context, this);
            }, error -> { }); // a picture that cannot be had is no loss
        }
        WebPlayback.changed(browser.context, this);
    }

    @Override
    public void onFeatures(GeckoSession from, MediaSession session, long can) {
        features = can;
        WebPlayback.changed(browser.context, this);
    }

    @Override
    public void onPositionState(GeckoSession from, MediaSession session, MediaSession.PositionState at) {
        duration = Double.isFinite(at.duration) ? at.duration : 0;
        position = at.position;
        rate = at.playbackRate;
        positioned = SystemClock.elapsedRealtime();
        WebPlayback.changed(browser.context, this);
    }

    // Permissions: what a page needs to play a video, nothing that reveals or interrupts

    @Override
    public GeckoResult<Integer> onContentPermissionRequest(GeckoSession from, ContentPermission asked) {
        boolean fine = switch (asked.permission) {
            case PERMISSION_AUTOPLAY_INAUDIBLE, PERMISSION_MEDIA_KEY_SYSTEM_ACCESS, PERMISSION_PERSISTENT_STORAGE -> true;
            default -> false;
        };

        return GeckoResult.fromValue(fine ? ContentPermission.VALUE_ALLOW : ContentPermission.VALUE_DENY);
    }
}
