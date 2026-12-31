package io.github.zinosaure.portolan;

import android.content.Context;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.text.format.Formatter;
import android.view.View;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.stream.Collectors;
import java.util.stream.Stream;

/** What takes the room on each disk, and where to win some back. */
public final class StorageActivity extends BaseActivity {
    private final Handler clock = new Handler(Looper.getMainLooper());
    private final Map<String, JSONObject> scans = new HashMap<>();
    private Server server;
    private Ui.Header header;
    private LinearLayout content;
    private List<Disk> disks = List.of();
    private boolean visible;

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        server = new Server(this);
        header = new Ui.Header(this, getString(R.string.storage_management)).action(R.drawable.refresh, R.string.reload, () -> look(true));
        content = Ui.column(this);
        content.setPadding(Ui.dp(this, 16), 0, Ui.dp(this, 16), Ui.dp(this, 16));
        ScrollView scroll = new ScrollView(this);
        scroll.addView(content);
        LinearLayout root = Ui.column(this);
        root.setFitsSystemWindows(true);
        root.addView(header);
        root.addView(scroll, new LinearLayout.LayoutParams(-1, 0, 1));
        Ui.addNavigation(this, root, null);
        setContentView(root);
    }

    @Override
    protected void onStart() {
        super.onStart();
        visible = true;
        look(false);
    }

    @Override
    protected void onStop() {
        super.onStop();
        visible = false;
        clock.removeCallbacksAndMessages(null);
    }

    private void look(boolean fresh) {
        clock.removeCallbacksAndMessages(null);

        if (disks.isEmpty()) {
            header.say(getString(R.string.loading));
        }
        server.<JSONArray>call("storage", new JSONObject(), found -> {
            disks = Disk.of(this, found);
            header.say("");
            draw();

            for (Disk disk : disks) {
                scan(disk, fresh);
            }
        }, header::say);
    }

    /** Asks until the server has looked everywhere. */
    private void scan(Disk disk, boolean fresh) {
        JSONObject request = new JSONObject();

        try {
            request.put("root", disk.name()).put("fresh", fresh);
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
        server.<JSONObject>call("scan", request, scan -> {
            scans.put(disk.name(), scan);
            draw();

            if (visible && !scan.optBoolean("done")) {
                clock.postDelayed(() -> scan(disk, false), 1500);
            }
        }, error -> { }); // a protected place: nothing to tell without its code
    }

    private String size(long bytes) {
        return Formatter.formatShortFileSize(this, bytes);
    }

    private void draw() {
        if (isDestroyed()) {
            return;
        }
        content.removeAllViews();

        for (Disk disk : disks) {
            LinearLayout card = Ui.card(this);
            card.setPadding(0, Ui.dp(this, 6), 0, Ui.dp(this, 8));

            LinearLayout top = Ui.line(this);
            top.setPadding(Ui.dp(this, 18), 0, Ui.dp(this, 6), 0);
            top.setMinimumHeight(Ui.dp(this, 50));
            top.setBackground(Ui.rounded(this, 0, Look.radius(this)));
            top.setAccessibilityDelegate(Ui.asButton);
            top.setOnClickListener(view -> FilesActivity.open(this, server.folder(disk.name(), "")));
            TextView name = Ui.title(this, disk.name(), 17);
            name.setSingleLine();
            LinearLayout texts = Ui.column(this);
            texts.addView(name);
            String about = Stream.of(disk.kind(), disk.model()).filter(text -> !text.isEmpty()).collect(Collectors.joining(" · "));

            if (!about.isEmpty()) {
                texts.setPadding(0, Ui.dp(this, 4), 0, Ui.dp(this, 8));
                texts.addView(Ui.text(this, about, 13.5f, R.attr.look_muted, 400));
            }
            top.addView(texts, new LinearLayout.LayoutParams(0, -2, 1));
            top.addView(Ui.chevron(this));
            card.addView(top);

            View gauge = disk.large(this);
            gauge.setPadding(Ui.dp(this, 18), 0, Ui.dp(this, 18), Ui.dp(this, 10));
            card.addView(gauge);

            JSONObject scan = scans.get(disk.name());
            boolean comparing = scan != null && scan.optInt("left") > 0;
            String so = scan == null ? "" : progress(this, scan);
            row(card, R.drawable.file, R.string.large_files, comparing ? "" : so, scan == null ? null : scan.optLong("large"),
                    () -> FilesActivity.show(this, disk.name(), FilesActivity.Special.LARGE));
            row(card, R.drawable.duplicate, R.string.duplicates, so, scan == null ? null : scan.optLong("twice"),
                    () -> FilesActivity.show(this, disk.name(), FilesActivity.Special.DUPLICATES));
            content.addView(card, Ui.wide(this, 8));
        }
        long waiting = disks.stream().flatMap(disk -> disk.places().stream()).mapToLong(Disk.Place::trash).sum();
        LinearLayout trash = Ui.card(this);
        row(trash, R.drawable.trash, R.string.trash, getString(R.string.trash_about), waiting, () -> FilesActivity.trash(this));
        ((Ui.Row) trash.getChildAt(0)).detail.setSingleLine(false);
        content.addView(trash, Ui.wide(this, 8));
        TextView note = Ui.text(this, getString(R.string.scan_note), 13, R.attr.look_muted, 400);
        note.setPadding(Ui.dp(this, 6), Ui.dp(this, 12), Ui.dp(this, 6), 0);
        content.addView(note);
    }

    /** How far the search is, or nothing when it is over. */
    static String progress(Context context, JSONObject scan) {
        if (scan.optBoolean("done")) {
            return "";
        }
        int left = scan.optInt("left");

        return context.getString(left > 0 ? R.string.comparing : R.string.looking, String.format("%,d", left > 0 ? left : scan.optInt("seen")));
    }

    private void row(LinearLayout card, int icon, int title, String about, Long bytes, Runnable open) {
        TextView size = Ui.text(this, bytes == null ? "…" : size(bytes), 15, R.attr.look_text, 700);
        size.setPadding(0, 0, Ui.dp(this, 12), 0);
        Ui.Row row = new Ui.Row(this).fill(icon, getString(title), about).end(size).tap(open);
        row.setMinimumHeight(Ui.dp(this, 54));
        card.addView(row);
    }
}
