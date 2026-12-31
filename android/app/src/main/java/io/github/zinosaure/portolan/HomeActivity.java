package io.github.zinosaure.portolan;

import android.Manifest;
import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;
import android.content.res.ColorStateList;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import android.text.TextUtils;
import android.view.Gravity;
import android.view.View;
import android.widget.FrameLayout;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.ScrollView;
import android.widget.TextView;

import org.json.JSONArray;
import org.json.JSONObject;

import java.util.List;
import java.util.Set;
import java.util.stream.Collectors;

/** What one can do, arranged as the chosen look has it. */
public final class HomeActivity extends BaseActivity {
    private static final int FEW = 6; // favourites, before one asks for the rest

    private final Handler clock = new Handler(Looper.getMainLooper());
    private final Runnable refresh = this::refresh;
    private Server server;
    private Library library;
    private Favourites favourites;
    private LinearLayout content;
    private Boolean online; // null until known
    private List<Disk> disks = List.of();
    private static JSONArray clouds; // null until known. Kept from one time to the next, or the screen would move under the finger as they arrive
    private static String of = ""; // the server they are about
    private JSONArray jobs = new JSONArray();
    private long cloudsAsked; // when, since the phone started
    private String drawn = "";
    private boolean visible, allFavourites;

    @Override
    Places part() {
        return Places.HOME;
    }

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        server = new Server(this);
        library = new Library(this);
        favourites = new Favourites(this, library, new Favicons(this, null), this::draw);

        if (!of.equals(server.id)) {
            of = server.id;
            clouds = null;
        }
        content = Ui.column(this);
        ScrollView scroll = new ScrollView(this);
        scroll.addView(content);
        LinearLayout root = Ui.column(this);
        root.setFitsSystemWindows(true);
        root.addView(scroll, new LinearLayout.LayoutParams(-1, 0, 1));
        Ui.addNavigation(this, root, Places.HOME);
        setContentView(root);
        draw();

    }

    /** This screen alone, the others gone: they were about another server. */
    static Intent fresh(Context context) {
        return new Intent(context, HomeActivity.class).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_CLEAR_TASK);
    }

    static void anew(Activity activity) {
        activity.startActivity(fresh(activity));
        activity.overridePendingTransition(0, 0);
    }

    /** The browser may be waiting underneath: going back leaves the app all the same. */
    @Override
    public void onBackPressed() {
        moveTaskToBack(true);
    }

    @Override
    protected void onDestroy() {
        library.close();
        super.onDestroy();
    }

    @Override
    protected void onStart() {
        super.onStart();
        visible = true;
        cloudsAsked = 0; // one may have come, or gone, meanwhile
        drawn = "";
        draw();
        refresh();
        DownloadWatcher.resume(this);
        Updater.daily(this, this::draw);
        // Asked here once, not over the sheet of a first download. Later it is in the settings.
        SharedPreferences asked = getSharedPreferences("asked", MODE_PRIVATE);

        if (Build.VERSION.SDK_INT >= 33 && server.paired() && !asked.getBoolean("notifications", false)
                && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
            asked.edit().putBoolean("notifications", true).apply();
            requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS}, 0);
        }
    }

    @Override
    protected void onStop() {
        super.onStop();
        visible = false;
        clock.removeCallbacks(refresh);
    }

    private void refresh() {
        clock.removeCallbacks(refresh);

        if (!server.paired()) {
            draw();

            return;
        }
        server.<JSONArray>call("places", new JSONObject(), places -> {
            online = true;
            disks = Disk.of(this, places);
            draw();
        }, error -> {
            online = false;
            draw();
        });
        server.<JSONArray>call("jobs", new JSONObject(), found -> {
            jobs = found;
            draw();
        }, error -> { });

        if (cloudsAsked == 0 || SystemClock.elapsedRealtime() - cloudsAsked > 60_000) { // each of them is asked in its turn: not as often as the rest
            cloudsAsked = SystemClock.elapsedRealtime();
            server.<JSONObject>call("clouds", new JSONObject(), found -> {
                clouds = found.optJSONArray("clouds");
                draw();
            }, error -> { });
            server.<JSONObject>call("home", new JSONObject(), news -> {
                Updater.learn(Updater.offered(news, server));
                draw();
            }, error -> { });
        }

        if (visible) {
            clock.postDelayed(refresh, 5000);
        }
    }

    // What the screen says

    private String status() {
        if (!server.paired()) {
            return getString(R.string.status_unpaired);
        }

        if (online == null) {
            return getString(R.string.status_searching);
        }

        if (!online) {
            return getString(R.string.status_offline);
        }

        return getString(server.far() ? R.string.status_public : R.string.status_home);
    }

    private JSONObject running() {
        for (int i = 0; i < jobs.length(); i++) {
            if (jobs.optJSONObject(i).optString("state").equals("running")) {
                return jobs.optJSONObject(i);
            }
        }

        return null;
    }

    private String downloads() {
        int going = 0;

        for (int i = 0; i < jobs.length(); i++) {
            if (Set.of("running", "queued").contains(jobs.optJSONObject(i).optString("state"))) {
                going++;
            }
        }

        if (going == 0) {
            return getString(R.string.nothing_going);
        }
        JSONObject job = running();

        return getResources().getQuantityString(R.plurals.going, going, going)
                + (job == null || job.optLong("size") == 0 ? "" : ", " + getString(R.string.percent, DownloadsActivity.thousandths(job) / 10));
    }

    private History.Played unfinished() {
        for (History.Played one : new History(this).all()) {
            if (one.unfinished()) {
                return one;
            }
        }

        return null;
    }

    private void go(Class<?> screen) {
        startActivity(new Intent(this, screen).addFlags(Intent.FLAG_ACTIVITY_REORDER_TO_FRONT));
    }

    private void play(History.Played one) {
        startActivity(one.file().into(new Intent(this, PlayerActivity.class)));
    }

    private void draw() {
        if (isDestroyed()) {
            return;
        }
        // Only when something changed: a redraw under a finger loses the tap.
        String room = disks.stream().map(disk -> disk.name() + disk.kind() + Disk.amount(this, disk.used(), disk.total())).collect(Collectors.joining());
        String now = server.name() + status() + downloads() + room + clouds + Updater.known() + running() + new History(this).all().hashCode() + server.lastFolder()
                + favourites.arranged(any -> true) + allFavourites;

        if (now.equals(drawn)) {
            return;
        }
        drawn = now;
        content.removeAllViews();

        switch (Look.current(this)) {
            case CONTROL -> control();
            case TILES -> tiles();
            case RESUME -> resume();
        }
    }

    private LinearLayout header() {
        LinearLayout header = Ui.line(this);
        header.setPadding(Ui.dp(this, 20), Ui.dp(this, 20), Ui.dp(this, 14), 0);
        header.addView(Ui.title(this, getString(R.string.app_name), 26), new LinearLayout.LayoutParams(0, -2, 1));
        header.addView(Ui.button(this, R.drawable.settings, R.string.settings, view -> go(SettingsActivity.class)));
        content.addView(header);
        int color = Boolean.FALSE.equals(online) ? R.attr.look_warn : R.attr.look_muted;

        if (!server.paired()) {
            TextView status = Ui.text(this, status(), 15, color, 400);
            status.setPadding(Ui.dp(this, 20), Ui.dp(this, 2), Ui.dp(this, 20), Ui.dp(this, 16));
            content.addView(status);

            return header;
        }
        // Which server, how it is, and the way to another one.
        LinearLayout line = Ui.line(this), texts = Ui.column(this);
        line.setPadding(Ui.dp(this, 14), Ui.dp(this, 7), Ui.dp(this, 10), Ui.dp(this, 7));
        line.setBackground(Ui.rounded(this, 0, Ui.dp(this, 16)));
        line.addView(Ui.icon(this, R.drawable.pc, R.attr.look_accent, 26));
        TextView name = Ui.text(this, server.name(), 16.5f, R.attr.look_text, 700);
        name.setSingleLine();
        name.setEllipsize(TextUtils.TruncateAt.END);
        texts.setPadding(Ui.dp(this, 13), 0, Ui.dp(this, 8), 0);
        texts.addView(name);
        texts.addView(Ui.text(this, status(), 14, color, 400));
        line.addView(texts, new LinearLayout.LayoutParams(0, -2, 1));
        line.addView(Ui.icon(this, R.drawable.down, R.attr.look_muted, 20));
        line.setAccessibilityDelegate(Ui.asButton);
        line.setContentDescription(getString(R.string.my_servers) + ", " + server.name() + ", " + status());
        line.setOnClickListener(view -> Servers.choose(this));
        LinearLayout.LayoutParams params = Ui.wide(this, 4);
        params.leftMargin = params.rightMargin = Ui.dp(this, 6);
        params.bottomMargin = Ui.dp(this, 12);
        content.addView(line, params);

        return header;
    }

    private void add(View view, float side, float above) {
        LinearLayout.LayoutParams params = Ui.wide(this, above);
        params.leftMargin = params.rightMargin = Ui.dp(this, side);
        content.addView(view, params);
    }

    /** What cannot wait at the bottom of a screen: the pairing of a phone that has no server, and a new version. */
    private void offers() {
        Updater.Update update = Updater.known();

        if (update != null) {
            LinearLayout card = Ui.card(this);
            card.addView(new Ui.Row(this).fill(R.drawable.download, getString(R.string.update_found, update.name()), getString(R.string.update_tap))
                    .end(Ui.chevron(this)).tap(() -> Updater.offer(this, update)));
            add(card, 16, 0);
            content.addView(Ui.space(this, 12));
        }

        if (server.paired()) {
            return;
        }
        add(Ui.primary(this, R.string.pair_this_phone, () -> Pairing.open(this, null)), 16, 0);
        content.addView(Ui.space(this, 12));
    }

    /** The favourites: their folders, then the rest. */
    private void favourites(float side) {
        List<Object> all = favourites.arranged(any -> true);

        if (all.isEmpty()) {
            TextView none = Ui.text(this, getString(R.string.no_favourites), 14, R.attr.look_muted, 400);
            none.setPadding(Ui.dp(this, side + 6), 0, Ui.dp(this, side + 6), 0);
            content.addView(none);

            return;
        }
        LinearLayout card = Ui.card(this);
        int left = (int) all.stream().filter(item -> item instanceof Favourites.One one && one.group().isEmpty()).count() - FEW;

        if (left < 2 || allFavourites) {
            left = 0;
        }

        for (Object item : all.subList(0, all.size() - left)) { // those that are in no folder come last
            boolean inside = item instanceof Favourites.One one && !one.group().isEmpty();

            if (card.getChildCount() > 0 && !inside) {
                card.addView(Ui.divider(this));
            }
            card.addView(favourites.fill(new Ui.Row(this), item).tap(() -> favourites.tap(item)));
        }

        if (left > 0) {
            card.addView(Ui.divider(this));
            card.addView(new Ui.Row(this).fill(R.drawable.down, getString(R.string.favourites_rest, left), "").tap(() -> {
                allFavourites = true;
                draw();
            }));
        }
        add(card, side, 0);
    }

    /** The disks, each opening on its folder, then what takes their room. */
    private void storage(float side) {
        if (disks.isEmpty()) {
            return;
        }
        section(R.string.storage);
        LinearLayout card = Ui.card(this);

        for (Disk disk : disks) {
            Ui.Row row = new Ui.Row(this);
            Disk.fill(row, disk.name(), disk.kind(), disk.used(), disk.total());
            card.addView(row.tap(() -> FilesActivity.open(this, server.folder(disk.name(), ""))));
            card.addView(Ui.divider(this));
        }
        card.addView(new Ui.Row(this).fill(R.drawable.gauge, getString(R.string.storage_management), getString(R.string.storage_about))
                .end(Ui.chevron(this)).tap(() -> go(StorageActivity.class)));
        add(card, side, 0);
    }

    /** The clouds, each opening on its files, then where they are added. */
    private void clouds(float side) {
        if (clouds == null) {
            return;
        }
        section(R.string.clouds);
        LinearLayout card = Ui.card(this);

        for (int i = 0; i < clouds.length(); i++) {
            JSONObject cloud = clouds.optJSONObject(i);
            String name = cloud.optString("name"), error = cloud.optString("error");
            card.addView(CloudsActivity.fill(new Ui.Row(this), name, cloud.optLong("used"), cloud.optLong("total"), error).tap(error.isEmpty()
                    ? () -> FilesActivity.open(this, server.folder(RemoteFile.CLOUD + name, "")) : () -> go(CloudsActivity.class)));
            card.addView(Ui.divider(this));
        }
        boolean none = clouds.length() == 0;
        card.addView(new Ui.Row(this).fill(none ? R.drawable.plus : R.drawable.settings, getString(none ? R.string.cloud_add_one : R.string.clouds_manage),
                getString(none ? R.string.clouds_about : R.string.clouds_manage_about)).end(Ui.chevron(this)).tap(() -> go(CloudsActivity.class)));
        add(card, side, 0);
    }

    // A: the state of the server first, then a list

    private void control() {
        header();
        offers();
        storage(16);
        clouds(16);
        section(R.string.favourites);
        favourites(16);
        content.addView(Ui.space(this, 12));
        History.Played last = unfinished();
        listed(R.drawable.globe, R.string.web, getString(R.string.web_about), () -> go(MainActivity.class));
        listed(R.drawable.folder, R.string.files_short, getString(R.string.files_about), () -> go(FilesActivity.class));
        listed(R.drawable.play, R.string.media, last == null ? getString(R.string.media_about)
                : getString(R.string.resume_name, last.file().name()), () -> go(MediaActivity.class));
        listed(R.drawable.transfers, R.string.downloads, downloads(), () -> go(DownloadsActivity.class));
        listed(R.drawable.terminal, R.string.terminal, getString(R.string.terminal_about), () -> Places.TERMINAL.go(this));
        listed(R.drawable.pc, R.string.apps, getString(R.string.apps_about), () -> Places.APPS.go(this));
        content.addView(Ui.space(this, 16));
    }

    private void listed(int icon, int title, String about, Runnable open) {
        View line = new View(this);
        line.setBackgroundColor(Look.color(this, R.attr.look_line));
        content.addView(line, new LinearLayout.LayoutParams(-1, 1));
        content.addView(new Ui.Row(this).fill(icon, getString(title), about).end(Ui.chevron(this)).tap(open));
    }

    // B: large tiles

    private void tiles() {
        header();
        offers();
        pair(tile(R.drawable.globe, R.string.web, getString(R.string.web_about), 0xFF1D4FD7, 0xFFFFFFFF, () -> go(MainActivity.class)),
                tile(R.drawable.folder, R.string.files_short, getString(R.string.files_about), 0xFFFFD166, 0xFF2B2000, () -> go(FilesActivity.class)));
        pair(tile(R.drawable.play, R.string.media, getString(R.string.media_about), 0xFF0F766E, 0xFFFFFFFF, () -> go(MediaActivity.class)),
                tile(R.drawable.transfers, R.string.downloads_short, downloads(), Look.color(this, R.attr.look_surface),
                        Look.color(this, R.attr.look_text), () -> go(DownloadsActivity.class)));
        section(R.string.favourites);
        favourites(20);
        storage(20);
        clouds(20);
        int quiet = Look.color(this, R.attr.look_raised), text = Look.color(this, R.attr.look_text);
        pair(tile(R.drawable.terminal, R.string.terminal, getString(R.string.terminal_about), quiet, text, () -> Places.TERMINAL.go(this)),
                tile(R.drawable.pc, R.string.apps, getString(R.string.apps_about), quiet, text, () -> Places.APPS.go(this)));
        content.addView(Ui.space(this, 16));
    }

    private void pair(View left, View right) {
        LinearLayout line = new LinearLayout(this);
        LinearLayout.LayoutParams first = new LinearLayout.LayoutParams(0, -1, 1), second = new LinearLayout.LayoutParams(0, -1, 1);
        first.rightMargin = Ui.dp(this, 12);
        line.addView(left, first);
        line.addView(right, second);
        add(line, 20, 12);
    }

    private View tile(int icon, int title, String about, int background, int color, Runnable open) {
        LinearLayout tile = Ui.column(this);
        tile.setBackground(Ui.rounded(this, background, Ui.dp(this, 22)));
        tile.setPadding(Ui.dp(this, 18), Ui.dp(this, 18), Ui.dp(this, 12), Ui.dp(this, 16));
        ImageView image = Ui.icon(this, icon, R.attr.look_text, 30);
        image.setImageTintList(ColorStateList.valueOf(color));
        tile.addView(image);
        tile.addView(Ui.space(this, open == null ? 10 : 34));
        TextView name = Ui.text(this, getString(title), 18, R.attr.look_text, 700), detail = Ui.text(this, about, 13.5f, R.attr.look_text, 400);
        name.setTextColor(color);
        detail.setTextColor(color);
        tile.addView(name);
        tile.addView(detail);

        if (open != null) {
            tile.setOnClickListener(view -> open.run());
        }

        return tile;
    }

    // C: what one was doing

    private void resume() {
        header();
        offers();
        section(R.string.section_resume);
        History.Played last = unfinished();

        if (last != null) {
            int on = R.attr.look_on_accent;
            LinearLayout card = Ui.column(this);
            card.setBackground(Ui.rounded(this, Look.color(this, R.attr.look_accent), Ui.dp(this, 24)));
            card.setPadding(Ui.dp(this, 20), Ui.dp(this, 18), Ui.dp(this, 20), Ui.dp(this, 18));
            LinearLayout top = Ui.line(this);
            top.addView(Ui.text(this, getString(R.string.resume_playing), 15, on, 700), new LinearLayout.LayoutParams(0, -2, 1));
            top.addView(Ui.icon(this, R.drawable.play, on, 28));
            card.addView(top);
            TextView name = Ui.title(this, last.file().name(), 20);
            name.setTextColor(Look.color(this, on));
            name.setMaxLines(2);
            name.setEllipsize(TextUtils.TruncateAt.END);
            card.addView(name, Ui.wide(this, 26));
            ProgressBar bar = DownloadsActivity.bar(this);
            bar.setProgress((int) (1000 * last.position() / last.duration()));
            bar.setProgressTintList(ColorStateList.valueOf(Look.color(this, on)));
            LinearLayout.LayoutParams thin = new LinearLayout.LayoutParams(-1, Ui.dp(this, 6));
            thin.topMargin = Ui.dp(this, 10);
            card.addView(bar, thin);
            card.addView(Ui.text(this, getString(R.string.stopped_at, MediaActivity.clock(last.position()), MediaActivity.clock(last.duration())),
                    14, on, 500), Ui.wide(this, 8));
            card.setOnClickListener(view -> play(last));
            add(card, 16, 0);
        }
        JSONObject job = running();
        LinearLayout downloads = Ui.card(this);
        downloads.addView(new Ui.Row(this).fill(R.drawable.transfers, job == null ? getString(R.string.downloads) : job.optString("name"),
                job == null ? downloads() : DownloadsActivity.describe(this, job)).end(Ui.chevron(this)).tap(() -> go(DownloadsActivity.class)));

        if (job != null && job.optLong("size") > 0) {
            LinearLayout.LayoutParams under = new LinearLayout.LayoutParams(-1, Ui.dp(this, 8));
            under.setMargins(Ui.dp(this, 62), 0, Ui.dp(this, 18), Ui.dp(this, 14));
            downloads.addView(new Gauge(this, DownloadsActivity.thousandths(job) / 1000.0, false), under);
        }

        if (last == null) {
            downloads.addView(Ui.divider(this), 0);
            downloads.addView(new Ui.Row(this).fill(R.drawable.play, getString(R.string.media), getString(R.string.media_about))
                    .end(Ui.chevron(this)).tap(() -> go(MediaActivity.class)), 0);
        }
        add(downloads, 16, last == null ? 0 : 10);

        section(R.string.favourites);
        favourites(16);
        storage(16);
        clouds(16);

        section(R.string.section_remote);
        LinearLayout both = Ui.line(this);

        for (int[] one : new int[][]{{R.drawable.terminal, R.string.terminal}, {R.drawable.pc, R.string.apps}}) {
            LinearLayout.LayoutParams half = new LinearLayout.LayoutParams(0, -2, 1);

            if (one[0] == R.drawable.pc) {
                half.leftMargin = Ui.dp(this, 10);
            }
            Ui.Row row = new Ui.Row(this).fill(one[0], getString(one[1]), "").tap(() -> (one[0] == R.drawable.terminal ? Places.TERMINAL : Places.APPS).go(this));
            row.setBackground(Ui.outlined(this, Look.radius(this)));
            row.setPadding(Ui.dp(this, 12), Ui.dp(this, 8), Ui.dp(this, 4), Ui.dp(this, 8));
            ((View) row.title.getParent()).setPadding(Ui.dp(this, 10), 0, 0, 0); // half a screen is little for a long name
            both.addView(row, half);
        }
        add(both, 16, 0);
        content.addView(Ui.space(this, 12));
    }

    private void section(int title) {
        TextView text = Ui.text(this, getString(title), 14, R.attr.look_accent, 700);
        text.setAccessibilityHeading(true);
        text.setPadding(Ui.dp(this, 22), Ui.dp(this, content.getChildCount() > 2 ? 20 : 0), Ui.dp(this, 20), Ui.dp(this, 8));
        content.addView(text);
    }
}
