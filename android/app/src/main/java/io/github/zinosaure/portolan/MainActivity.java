package io.github.zinosaure.portolan;

import android.app.Activity;
import android.app.Dialog;
import android.app.PendingIntent;
import android.app.PictureInPictureParams;
import android.app.RemoteAction;
import android.content.ActivityNotFoundException;
import android.content.BroadcastReceiver;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.pm.ActivityInfo;
import android.content.pm.PackageManager;
import android.content.pm.ShortcutInfo;
import android.content.pm.ShortcutManager;
import android.content.res.Configuration;
import android.graphics.drawable.Drawable;
import android.graphics.drawable.Icon;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.text.format.DateUtils;
import android.text.format.Formatter;
import android.view.Gravity;
import android.view.KeyEvent;
import android.view.View;
import android.view.ViewGroup;
import android.view.WindowInsets;
import android.view.WindowInsetsController;
import android.view.WindowManager;
import android.view.inputmethod.EditorInfo;
import android.view.inputmethod.InputMethodManager;
import android.widget.EditText;
import android.widget.ImageButton;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.TextView;
import android.widget.Toast;

import org.json.JSONObject;
import org.mozilla.geckoview.GeckoSession;
import org.mozilla.geckoview.GeckoView;
import org.mozilla.geckoview.WebResponse;

import java.net.URISyntaxException;
import java.util.ArrayList;
import java.util.List;
import java.util.stream.Collectors;
import java.util.function.Consumer;

/** The browser window: a bar, a page, and the menus around them. */
public final class MainActivity extends BaseActivity implements Browser.Ui, AddressBar.Owner {
    private static final String PAIRING = Pairing.SCHEME;
    private static final String PLAY_PAUSE = "io.github.zinosaure.portolan.PLAY_PAUSE";
    private static final int FILES = 1;

    private Browser browser;
    private AddressBar bar;
    private LinearLayout findBar;
    private TextView matches;
    private EditText sought;
    private ProgressBar progress;
    private GeckoView page;
    private Dialog panel;
    private Sheet asked; // the way out
    private boolean fullScreen, stopped;
    private Consumer<Uri[]> filesPicked;

    @Override
    Places part() {
        return Places.INTERNET;
    }

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        browser = Browser.get(this);
        buildWindow();
        browser.attach(this);

        if (state == null) {
            open(getIntent());
        }
    }

    /** Nothing loads before one said which way to go out. When there is no choice, nothing is asked. */
    private void chooseExit() {
        if (asked != null && asked.isShowing()) {
            return;
        }

        if (browser.exits.open()) {
            browser.exits.stay();

            return;
        }
        browser.exits.ready(choice -> {
            if (isDestroyed() || stopped) {
                return;
            }

            if (choice) {
                askExit("");
            } else {
                browser.exits.plain(() -> { }, error -> { });
            }
        });
    }

    @Override
    public void askExit(String problem) {
        if (asked != null) {
            asked.dismiss();
        }
        asked = new ExitSheet(this, browser.exits, () -> {
            if (isTaskRoot()) {
                goHome();
            }
            finish();
        }).show(problem);
    }

    private void buildWindow() {
        bar = new AddressBar(this, browser.library, this);
        progress = new ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal);
        progress.setVisibility(View.INVISIBLE);
        page = new GeckoView(this);

        sought = Ui.field(this, "", getString(R.string.find));
        sought.setTextSize(15);
        sought.setImeOptions(EditorInfo.IME_ACTION_SEARCH);
        sought.setOnEditorActionListener((view, action, event) -> {
            if (event == null || event.getAction() == KeyEvent.ACTION_DOWN) {
                find(GeckoSession.FINDER_FIND_FORWARD);
            }

            return true;
        });
        matches = Ui.text(this, "", 14, R.attr.look_muted, 500);
        matches.setPadding(dp(10), 0, dp(4), 0);
        findBar = new LinearLayout(this);
        findBar.setGravity(Gravity.CENTER_VERTICAL);
        findBar.setPadding(dp(12), dp(6), dp(6), dp(6));
        findBar.addView(sought, new LinearLayout.LayoutParams(0, -2, 1));
        findBar.addView(matches);
        findBar.addView(button(R.drawable.up, R.string.previous, view -> find(GeckoSession.FINDER_FIND_BACKWARDS)));
        findBar.addView(button(R.drawable.down, R.string.next, view -> find(GeckoSession.FINDER_FIND_FORWARD)));
        findBar.addView(button(R.drawable.close, R.string.close, view -> closeFind()));
        findBar.setVisibility(View.GONE);

        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setFitsSystemWindows(true);
        // Takes the focus first: Android would give it to the address, unasked, on every return.
        root.setFocusableInTouchMode(true);
        root.setDescendantFocusability(ViewGroup.FOCUS_BEFORE_DESCENDANTS);
        root.addView(page, new LinearLayout.LayoutParams(-1, 0, 1));
        root.addView(progress, new LinearLayout.LayoutParams(-1, dp(3)));
        root.addView(findBar);
        root.addView(bar, margins(5, 6));
        setContentView(root);
    }

    private LinearLayout.LayoutParams margins(int above, int below) {
        LinearLayout.LayoutParams params = new LinearLayout.LayoutParams(-1, -2);
        params.setMargins(dp(12), dp(above), dp(12), dp(below));

        return params;
    }

    private ImageButton button(int icon, int description, View.OnClickListener action) {
        return Ui.button(this, icon, description, action);
    }

    private TextView textButton(int label, Runnable action) {
        TextView button = Ui.text(this, getString(label), 15, R.attr.look_accent, 700);
        button.setGravity(Gravity.CENTER);
        button.setMinHeight(dp(Ui.BUTTON_HEIGHT));
        button.setPadding(dp(12), 0, dp(12), 0);
        button.setBackground(Ui.rounded(this, 0, dp(14)));
        button.setAccessibilityDelegate(Ui.asButton);
        button.setOnClickListener(view -> action.run());

        return button;
    }

    private int dp(int value) {
        return (int) (value * getResources().getDisplayMetrics().density);
    }

    @Override
    protected void onStart() {
        super.onStart();
        stopped = false;
        bar.rest();
        browser.attach(this); // another screen may have picked or closed a tab
        browser.adBlocker.install();
        DownloadWatcher.resume(this);
        browser.news.check();
        chooseExit();
    }

    @Override
    protected void onStop() {
        super.onStop();
        stopped = true;
        browser.exits.leave();
        browser.save();
    }

    @Override
    protected void onDestroy() {
        if (panel != null) {
            panel.dismiss();
        }

        if (asked != null) {
            asked.dismiss();
        }
        page.releaseSession();
        browser.detach(this);
        super.onDestroy();
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        open(intent);
    }

    private void open(Intent intent) {
        Uri uri = intent.getData();
        Tab playing = WebPlayback.playing();

        if (intent.getBooleanExtra("playing", false) && playing != null && browser.tabs().contains(playing)) {
            browser.select(playing);
        }

        if (uri == null) {
            return;
        }

        if (PAIRING.equals(uri.getScheme())) {
            Pairing.open(this, uri);
        } else if (uri.toString().matches("(?i)https?://.*")) {
            browser.open(uri.toString(), false);
        }
    }

    @Override
    public void go(String typed) {
        page.requestFocus();

        if (typed.startsWith(PAIRING + ":")) {
            Pairing.open(this, Uri.parse(typed));
        } else {
            browser.current().load(toUri(typed));
        }
    }

    private void goHome() {
        startActivity(new Intent(this, HomeActivity.class).addFlags(Intent.FLAG_ACTIVITY_REORDER_TO_FRONT));
    }

    @Override
    public void openTabs() {
        startActivity(new Intent(this, TabsActivity.class));
    }

    private void openBlocker() {
        if (browser.adBlocker.ready()) {
            browser.adBlocker.open(browser.current());
        } else {
            browser.adBlocker.install();
            Toast.makeText(this, R.string.ad_blocker_missing, Toast.LENGTH_LONG).show();
        }
    }

    @Override
    public boolean step(int by) {
        return browser.step(by);
    }

    private static String toUri(String typed) {
        if (typed.matches("(?i)(https?|about|view-source):.*")) {
            return typed;
        }

        if (typed.matches("(?i)(localhost|\\d+(\\.\\d+){3})(:\\d+)?(/.*)?")) {
            return "http://" + typed;
        }

        if (typed.matches("\\S+\\.[^\\s.]{2,}")) {
            return "https://" + typed;
        }

        return Browser.HOME + "?q=" + Uri.encode(typed);
    }

    @Override
    public void onBackPressed() {
        Tab tab = browser.current();

        if (fullScreen) {
            tab.session.exitFullScreen();
        } else if (bar.editing()) {
            bar.rest();
        } else if (findBar.getVisibility() == View.VISIBLE) {
            closeFind();
        } else if (tab.canGoBack) {
            tab.session.goBack();
        } else if (tab.opener != null) {
            browser.close(tab);
        } else {
            goHome();
        }
    }

    // What the browser tells the window

    @Override
    public MainActivity activity() {
        return this;
    }

    @Override
    public void show(Tab tab) {
        if (page.getSession() != tab.session) {
            closeFind();
            page.releaseSession();
            page.setSession(tab.session);
        }
        // Private pages stay out of the recent apps. Before Android 13 that also forbids the screenshots, which are the person's own business.
        if (Build.VERSION.SDK_INT >= 33) {
            setRecentsScreenshotEnabled(!tab.secret);
        } else {
            getWindow().setFlags(tab.secret ? WindowManager.LayoutParams.FLAG_SECURE : 0, WindowManager.LayoutParams.FLAG_SECURE);
        }
        changed(tab);
    }

    @Override
    public void changed(Tab tab) {
        if (isInPictureInPictureMode()) {
            setPictureInPictureParams(pictureParams(0, 0));
        }
        bar.show(tab, browser.tabs().size(), browser.exits);
        progress.setVisibility(tab.progress < 100 ? View.VISIBLE : View.INVISIBLE);
        progress.setProgress(tab.progress);
    }

    @Override
    public void download(WebResponse response) {
        browser.bridge.sent(response.uri, request -> new DownloadSheet(this, new Server(this), response, request).show());
    }

    @Override
    public void contextMenu(Tab tab, GeckoSession.ContentDelegate.ContextElement element) {
        String link = element.linkUri, media = element.srcUri;
        boolean image = element.type == GeckoSession.ContentDelegate.ContextElement.TYPE_IMAGE;
        boolean linked = link != null && link.startsWith("http"), shown = media != null && media.startsWith("http");

        if (!linked && !shown) {
            return;
        }
        Sheet sheet = new Sheet(this).head(linked ? R.drawable.link : image ? R.drawable.image : R.drawable.video,
                Uri.parse(linked ? link : media).getHost(), linked ? link : media);

        if (linked) {
            sheet.section(R.string.section_link);
            sheet.tile(R.drawable.plus, R.string.open_in_tab, () -> browser.open(link, tab.secret));

            if (!tab.secret) {
                sheet.tile(R.drawable.lock, R.string.open_in_secret, () -> browser.open(link, true));
            }
            sheet.tile(R.drawable.download, R.string.download_link, () -> downloadLink(tab, link));
            sheet.tile(R.drawable.copy, R.string.copy_link, () -> copy(link));
            sheet.tile(R.drawable.share, R.string.share, () -> share(link));
        }

        if (shown) {
            sheet.section(image ? R.string.section_image : R.string.section_media);
            sheet.tile(R.drawable.download, image ? R.string.download_image : R.string.download_media, () -> downloadLink(tab, media));
            sheet.tile(R.drawable.plus, R.string.open_in_tab, () -> browser.open(media, tab.secret));
            sheet.tile(R.drawable.copy, R.string.copy_link, () -> copy(media));
        }
        sheet.show();
    }

    private void copy(String text) {
        getSystemService(ClipboardManager.class).setPrimaryClip(ClipData.newPlainText("", text));
    }

    private void share(String address) {
        startActivity(Intent.createChooser(new Intent(Intent.ACTION_SEND).setType("text/plain").putExtra(Intent.EXTRA_TEXT, address), null));
    }

    private void downloadLink(Tab tab, String url) {
        browser.bridge.wouldSend(url, tab.url, tab.secret, false,
                request -> new DownloadSheet(this, new Server(this), url, null, request).show());
    }

    /** Another app was asked for: mail, phone, magnet, or a site's own. */
    @Override
    public void openElsewhere(Tab tab, String uri) {
        Intent intent;

        try {
            intent = uri.startsWith("intent:") ? Intent.parseUri(uri, Intent.URI_INTENT_SCHEME)
                    : new Intent(Intent.ACTION_VIEW, Uri.parse(uri));
        } catch (URISyntaxException e) {
            return;
        }

        if (PAIRING.equals(intent.getScheme())) {
            return; // never on a page's initiative
        }
        // A page may only reach what an app offers to browsers.
        intent.addCategory(Intent.CATEGORY_BROWSABLE).setComponent(null).setSelector(null);
        intent.setFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
        String fallback = intent.getStringExtra("browser_fallback_url");
        intent.replaceExtras((Bundle) null);
        Sheet.confirm(this, getString(R.string.open_elsewhere), String.valueOf(intent.getDataString()), R.string.open, () -> {
            try {
                startActivity(intent);
            } catch (ActivityNotFoundException | SecurityException e) {
                if (fallback != null && fallback.startsWith("http")) {
                    tab.load(fallback);
                } else {
                    Toast.makeText(this, R.string.no_app, Toast.LENGTH_LONG).show();
                }
            }
        });
    }

    @Override
    public void fullScreen(boolean full) {
        fullScreen = full;
        bar.setVisibility(full ? View.GONE : View.VISIBLE);
        hideSwitcher(full);
        progress.setVisibility(full ? View.GONE : View.INVISIBLE);
        setRequestedOrientation(full ? ActivityInfo.SCREEN_ORIENTATION_FULL_USER : ActivityInfo.SCREEN_ORIENTATION_UNSPECIFIED);
        WindowInsetsController system = getWindow().getInsetsController();

        if (full) {
            system.setSystemBarsBehavior(WindowInsetsController.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE);
            system.hide(WindowInsets.Type.systemBars());
        } else {
            system.show(WindowInsets.Type.systemBars());
        }
    }

    @Override
    public void showPanel(GeckoSession session) {
        if (panel != null) {
            panel.dismiss();
        }
        GeckoView view = new GeckoView(this);
        view.setSession(session);
        Dialog dialog = new Dialog(this);
        dialog.setContentView(view);
        dialog.getWindow().setLayout(-1, getResources().getDisplayMetrics().heightPixels * 6 / 10);
        dialog.getWindow().setGravity(Gravity.BOTTOM);
        dialog.setOnDismissListener(d -> {
            view.releaseSession();
            session.close();

            if (panel == dialog) {
                panel = null;
            }
        });
        session.setContentDelegate(new GeckoSession.ContentDelegate() {
            @Override
            public void onCloseRequest(GeckoSession from) {
                dialog.dismiss();
            }
        });
        panel = dialog;
        dialog.show();
    }

    // Menu

    @Override
    public void menu() {
        Tab tab = browser.current();
        boolean web = tab.url.startsWith("http"), marked = browser.library.has(Library.BOOKMARKS, tab.url);
        Sheet sheet = new Sheet(this).card();
        Places.tiles(sheet.section(R.string.navigation), this, Places.INTERNET);

        if (web) {
            sheet.card();
            sheet.section(R.string.to_download);
            long sounds = tab.videos.stream().filter(Video::audio).count(), films = tab.videos.size() - sounds;
            int files = PageFilesActivity.count(tab);
            sheet.item(R.drawable.video_down, getString(R.string.videos_found), platform(tab.url) ? getString(R.string.video_of_page)
                    : films == 0 ? getString(tab.locked ? R.string.videos_locked : R.string.no_video) : elements(films), () -> videos(tab, null, false));
            sheet.item(R.drawable.music, getString(R.string.sounds_found), sounds == 0 ? getString(R.string.no_sound) : elements(sounds), () -> sounds(tab));
            sheet.item(R.drawable.link, getString(R.string.page_files), files == 0 ? getString(R.string.no_link) : elements(files), () -> PageFilesActivity.open(this, tab));
        }
        sheet.card();
        sheet.section(R.string.browser);
        sheet.tile(R.drawable.plus, R.string.new_tab, () -> browser.open(Browser.HOME, false));
        sheet.tile(R.drawable.lock, R.string.new_secret_tab, () -> browser.open(Browser.HOME, true));
        sheet.tile(R.drawable.bookmarks, R.string.bookmarks, () -> startActivity(LibraryActivity.of(this, Library.BOOKMARKS)));
        sheet.tile(R.drawable.history, R.string.history, () -> startActivity(LibraryActivity.of(this, Library.HISTORY)));

        if (browser.exits.choice()) {
            sheet.item(R.drawable.key, getString(R.string.exit_which), browser.exits.label(), () -> askExit(""));
        }
        sheet.item(R.drawable.settings, R.string.settings, () -> startActivity(new Intent(this, SettingsActivity.class)));

        Updater.Update update = Updater.known();

        if (update != null) {
            sheet.item(R.drawable.download, getString(R.string.update, update.name()), "", () -> Updater.install(this, update));
        }

        if (web) {
            sheet.card();
            LinearLayout top = sheet.title(String.valueOf(Uri.parse(tab.url).getHost()).replaceFirst("^www\\.", ""));
            String stopped = AdBlocker.count(tab);
            ImageButton shield = button(R.drawable.shield, R.string.ad_blocker, view -> {
                sheet.dismiss();
                openBlocker();
            });

            if (!stopped.isEmpty()) {
                shield.setContentDescription(getString(R.string.ad_blocker) + " (" + stopped + ")");
            }
            top.addView(shield);
            top.addView(button(R.drawable.share, R.string.share, view -> {
                sheet.dismiss();
                share(tab.url);
            }));
            sheet.line();
            sheet.item(R.drawable.search, R.string.find, this::openFind);
            sheet.item(R.drawable.text_size, getString(R.string.text_size), getString(R.string.percent, Zoom.percent(this)), this::textSize);
            sheet.item(tab.desktop ? R.drawable.phone : R.drawable.pc, tab.desktop ? R.string.mobile_site : R.string.desktop_site,
                    () -> tab.setDesktop(!tab.desktop));
            sheet.item(R.drawable.to_home, R.string.to_home_screen, () -> toHomeScreen(tab));
        }
        LinearLayout icons = Ui.line(this); // always in sight, whatever the length of the rest
        sheet.icon(icons, R.drawable.forward, R.string.forward, tab.canGoForward ? tab.session::goForward : null);
        sheet.icon(icons, marked ? R.drawable.star_off : R.drawable.star, marked ? R.string.unbookmark : R.string.bookmark, !web ? null : () -> {
            if (marked) {
                browser.library.remove(Library.BOOKMARKS, tab.url);
            } else {
                browser.library.bookmark(tab.url, tab.title);
            }
        });
        sheet.icon(icons, R.drawable.close, R.string.close_tab, () -> browser.close(tab));
        sheet.icon(icons, R.drawable.refresh, R.string.reload, tab.session::reload);
        sheet.footCard(icons);
        sheet.show();
    }

    private String elements(long count) {
        return getResources().getQuantityString(R.plurals.elements, (int) count, (int) count);
    }

    private void textSize() {
        Sheet sheet = new Sheet(this).head(R.drawable.text_size, getString(R.string.text_size), getString(R.string.text_size_about));
        LinearLayout line = sheet.icons();
        TextView now = Ui.title(this, getString(R.string.percent, Zoom.percent(this)), 24);
        now.setGravity(Gravity.CENTER);

        for (int way : new int[]{-1, 0, 1}) {
            if (way == 0) {
                line.addView(now, new LinearLayout.LayoutParams(0, -2, 1));
                continue;
            }
            ImageButton change = button(way < 0 ? R.drawable.minus : R.drawable.plus, way < 0 ? R.string.smaller : R.string.larger, view -> {
                Zoom.change(this, browser.runtime, way);
                now.setText(getString(R.string.percent, Zoom.percent(this)));
            });
            change.setBackground(Ui.rounded(this, Look.color(this, R.attr.look_raised), dp(20)));
            line.addView(change, new LinearLayout.LayoutParams(dp(84), dp(58)));
        }
        sheet.buttons(R.string.ok, () -> { }, R.string.usual_size, () -> {
            Zoom.change(this, browser.runtime, 0);
            now.setText(getString(R.string.percent, 100));
        }).show();
    }

    private void toHomeScreen(Tab tab) {
        ShortcutManager manager = getSystemService(ShortcutManager.class);

        if (!manager.isRequestPinShortcutSupported()) {
            Toast.makeText(this, R.string.no_shortcut, Toast.LENGTH_LONG).show();

            return;
        }
        String label = tab.label(this);
        manager.requestPinShortcut(new ShortcutInfo.Builder(this, tab.url).setShortLabel(label.substring(0, Math.min(label.length(), 25)))
                .setIcon(Icon.createWithResource(this, R.mipmap.icon))
                .setIntent(new Intent(Intent.ACTION_VIEW, Uri.parse(tab.url), this, MainActivity.class)).build(), null);
    }

    // Videos

    /** One of the buttons beside a video. */
    @Override
    public void watch(Tab tab, JSONObject said) {
        if (tab != browser.current()) {
            return;
        }

        switch (said.optString("act")) {
            case "video", "sound" -> videos(tab, said, said.optString("act").equals("sound"));
            case "small" -> small(said.optInt("width"), said.optInt("height"));
            default -> Toast.makeText(this, R.string.site_refuses, Toast.LENGTH_LONG).show();
        }
    }

    /** What the page plays: straight to the download, or first which one. Said is null from the menu. */
    private void videos(Tab tab, JSONObject said, boolean sound) {
        if (tab.locked && said == null && tab.videos.isEmpty()) {
            Sheet.say(this, getString(R.string.videos_found), getString(R.string.locked_about));

            return;
        }
        String frame = said == null ? tab.url : said.optString("page");
        boolean platform = platform(frame);
        List<Video> found = platform ? List.of() : said == null ? tab.found().stream().filter(one -> !one.audio()).collect(Collectors.toList()) : Video.watched(tab.found(), said.optString("src"), said.optDouble("seconds", 0));

        if (found.isEmpty()) {
            if (said == null && !platform) {
                Sheet.say(this, getString(R.string.videos_found), getString(R.string.no_video_about));

                return;
            }
            ask(tab, Video.on(frame, said == null ? "" : said.optString("from")), sound);

            return;
        }
        if (found.size() == 1) {
            ask(tab, found.get(0), sound);

            return;
        }
        which(tab, found, R.drawable.video, R.string.videos_found, sound);
    }

    private void sounds(Tab tab) {
        List<Video> found = tab.found().stream().filter(Video::audio).collect(Collectors.toList());

        if (found.isEmpty()) {
            Sheet.say(this, getString(R.string.sounds_found), getString(R.string.no_sound_about));
        } else if (found.size() == 1) {
            ask(tab, found.get(0), false);
        } else {
            which(tab, found, R.drawable.music, R.string.sounds_found, false);
        }
    }

    private void which(Tab tab, List<Video> found, int icon, int title, boolean sound) {
        Sheet sheet = new Sheet(this).head(icon, getString(title), tab.label(this));

        for (Video one : found) {
            String kind = (one.seconds() > 0 ? DateUtils.formatElapsedTime(Math.round(one.seconds())) + " · " : "")
                    + (one.audio() ? one.extension(false) : getString(one.stream() || one.site() ? R.string.video_stream : R.string.video_file))
                    + (one.size() > 0 ? " · " + Formatter.formatShortFileSize(this, one.size()) : "");
            Uri address = Uri.parse(one.url());
            sheet.choice(icon, kind, address.getHost() + " · " + address.getLastPathSegment(), false, () -> ask(tab, one, sound));
        }
        sheet.show();
    }

    /** YouTube and others show lists of their own, that only the tool of the server can read. */
    private static boolean platform(String address) {
        return address.matches("(?i)https?://([^/]*\\.)?(youtube(-nocookie)?\\.com|youtu\\.be|vimeo\\.com|dailymotion\\.com)/.*");
    }

    private void ask(Tab tab, Video video, boolean sound) {
        if (video.site()) {
            new DownloadSheet(this, new Server(this), video, tab.label(this), sound, null).show();

            return;
        }
        browser.bridge.wouldSend(video.url(), video.page(), tab.secret, true,
                request -> new DownloadSheet(this, new Server(this), video, tab.label(this), sound, request).show());
    }

    // The small window

    /** The page has just put its video in full screen: the whole of this screen then becomes the window. */
    private void small(int width, int height) {
        if (isFinishing() || !getPackageManager().hasSystemFeature(PackageManager.FEATURE_PICTURE_IN_PICTURE)) {
            return;
        }

        try {
            enterPictureInPictureMode(pictureParams(width, height));
        } catch (IllegalStateException | IllegalArgumentException e) { // forbidden in the settings of Android
            Toast.makeText(this, R.string.no_small, Toast.LENGTH_LONG).show();
        }
    }

    private PictureInPictureParams pictureParams(int width, int height) {
        PictureInPictureParams.Builder params = new PictureInPictureParams.Builder();

        if (width > 0 && height > 0) {
            params.setAspectRatio(PlayerActivity.ratio(width, height));
        }
        Tab tab = browser.current();
        boolean playing = tab.playing;
        params.setActions(List.of(new RemoteAction(Icon.createWithResource(this, playing ? R.drawable.pause : R.drawable.play),
                getString(playing ? R.string.pause : R.string.resume), getString(playing ? R.string.pause : R.string.resume),
                PendingIntent.getBroadcast(this, 7, new Intent(PLAY_PAUSE).setPackage(getPackageName()), PendingIntent.FLAG_IMMUTABLE))));

        return params.build();
    }

    private final BroadcastReceiver playPause = new BroadcastReceiver() {
        @Override
        public void onReceive(Context context, Intent intent) {
            Tab tab = browser.current();

            if (tab.media == null) {
                return;
            }

            if (tab.playing) {
                tab.media.pause();
            } else {
                tab.media.play();
            }
        }
    };

    @Override
    public void onPictureInPictureModeChanged(boolean small, Configuration configuration) {
        super.onPictureInPictureModeChanged(small, configuration);

        if (small) {
            registerReceiver(playPause, new IntentFilter(PLAY_PAUSE), Context.RECEIVER_NOT_EXPORTED);

            return;
        }
        unregisterReceiver(playPause);
        Tab tab = browser.current();
        // Closed rather than enlarged: the video stops with its window.
        if (isStopping() && tab.media != null) {
            tab.media.pause();
        }

        if (fullScreen) {
            tab.session.exitFullScreen();
        }
    }

    private boolean isStopping() {
        return !hasWindowFocus() && stopped;
    }

    private void openFind() {
        findBar.setVisibility(View.VISIBLE);
        sought.requestFocus();
        getSystemService(InputMethodManager.class).showSoftInput(sought, 0);
        browser.current().session.getFinder().setDisplayFlags(GeckoSession.FINDER_DISPLAY_HIGHLIGHT_ALL);
    }

    private void find(int direction) {
        String text = sought.getText().toString();

        if (text.isEmpty()) {
            return;
        }
        browser.current().session.getFinder().find(text, direction).accept(result ->
                matches.setText(getString(R.string.matches, result.found ? result.current : 0, Math.max(0, result.total))));
    }

    private void closeFind() {
        if (findBar.getVisibility() != View.VISIBLE) {
            return;
        }
        findBar.setVisibility(View.GONE);
        matches.setText("");
        sought.setText("");
        getSystemService(InputMethodManager.class).hideSoftInputFromWindow(sought.getWindowToken(), 0);

        if (page.getSession() != null && page.getSession().isOpen()) {
            page.getSession().getFinder().clear();
        }
    }

    // Files a page asks for

    void pickFiles(String[] types, boolean several, Consumer<Uri[]> picked) {
        if (filesPicked != null) {
            filesPicked.accept(new Uri[0]);
        }
        filesPicked = picked;
        Intent intent = new Intent(Intent.ACTION_GET_CONTENT).addCategory(Intent.CATEGORY_OPENABLE).setType("*/*")
                .putExtra(Intent.EXTRA_ALLOW_MULTIPLE, several);

        if (types != null && types.length > 0) {
            intent.putExtra(Intent.EXTRA_MIME_TYPES, types);
        }
        startActivityForResult(intent, FILES);
    }

    @Override
    protected void onActivityResult(int request, int outcome, Intent data) {
        super.onActivityResult(request, outcome, data);

        if (request != FILES || filesPicked == null) {
            return;
        }
        List<Uri> uris = new ArrayList<>();

        if (outcome == RESULT_OK && data != null) {
            if (data.getClipData() != null) {
                for (int i = 0; i < data.getClipData().getItemCount(); i++) {
                    uris.add(data.getClipData().getItemAt(i).getUri());
                }
            } else if (data.getData() != null) {
                uris.add(data.getData());
            }
        }
        // Never one of this app's own files, whatever answered.
        uris.removeIf(uri -> !"content".equals(uri.getScheme()));
        filesPicked.accept(uris.toArray(new Uri[0]));
        filesPicked = null;
    }
}
