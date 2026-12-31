package io.github.zinosaure.portolan;

import android.content.Context;
import android.content.Intent;
import android.os.Bundle;
import android.text.format.Formatter;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import org.json.JSONArray;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.List;
import java.util.Set;

/** What was played lately, to go on with. */
public final class MediaActivity extends LockedActivity {
    private final List<RemoteFile> downloaded = new ArrayList<>();
    private LinearLayout list;

    @Override
    Places part() {
        return Places.MEDIA;
    }

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        Ui.Header header = new Ui.Header(this, getString(R.string.media)).action(R.drawable.trash, R.string.clear, () -> {
            new History(this).clear();
            fill();
        });
        list = Ui.column(this);
        list.setPadding(Ui.dp(this, 8), 0, Ui.dp(this, 8), Ui.dp(this, 16));
        ScrollView scroll = new ScrollView(this);
        scroll.addView(list);
        LinearLayout root = Ui.column(this);
        root.setFitsSystemWindows(true);
        root.addView(header);
        root.addView(scroll, new LinearLayout.LayoutParams(-1, 0, 1));
        Ui.addNavigation(this, root, Places.MEDIA);
        setContentView(root);
    }

    @Override
    void unlocked() {
        fill();
        ask();
    }

    @Override
    protected void onRestart() {
        super.onRestart();
        fill();
        ask();
    }

    private void section(int title) {
        TextView text = Ui.text(this, getString(title), 13.5f, R.attr.look_accent, 700);
        text.setAccessibilityHeading(true);
        text.setPadding(Ui.dp(this, 12), Ui.dp(this, list.getChildCount() == 0 ? 0 : 16), 0, Ui.dp(this, 4));
        list.addView(text);
    }

    /** What the server has downloaded and was not played yet. */
    private void ask() {
        Server server = new Server(this);

        if (!server.paired()) {
            return;
        }
        server.<JSONArray>call("jobs", new JSONObject(), jobs -> {
            downloaded.clear();

            for (int i = 0; i < jobs.length(); i++) {
                JSONObject job = jobs.optJSONObject(i);

                if (!job.optString("state").equals("done") || !Set.of("", "video", "sound").contains(job.optString("kind"))) {
                    continue;
                }
                RemoteFile file = new RemoteFile(server.id, job.optString("root"), job.optString("dir"), job.optString("name"), false, job.optLong("received"), 0, false, false);

                if (file.kind() == RemoteFile.Kind.VIDEO || file.kind() == RemoteFile.Kind.AUDIO) {
                    downloaded.add(file);
                }
            }

            if (!isDestroyed()) {
                fill();
            }
        }, error -> { });
    }

    private void fill() {
        list.removeAllViews();
        List<History.Played> all = new History(this).all();
        List<RemoteFile> waiting = new ArrayList<>(downloaded);
        waiting.removeIf(file -> all.stream().anyMatch(one -> one.file().uri().equals(file.uri())));

        if (!waiting.isEmpty()) {
            section(R.string.to_watch);

            for (RemoteFile file : waiting) {
                list.addView(new Ui.Row(this).fill(file.icon(), file.name(), Formatter.formatShortFileSize(this, file.size()) + " · "
                        + new Server.Folder(file.server(), file.root(), file.dir()).label(this)).tap(() -> startActivity(file.into(new Intent(this, PlayerActivity.class)))));
            }

            if (!all.isEmpty()) {
                section(R.string.already_seen);
            }
        }

        for (History.Played one : all) {
            list.addView(new Ui.Row(this).fill(one.file().icon(), one.file().name(), about(this, one))
                    .tap(() -> startActivity(one.file().into(new Intent(this, PlayerActivity.class)))));
        }

        if (all.isEmpty() && waiting.isEmpty()) {
            TextView nothing = Ui.text(this, getString(R.string.no_media), 15, R.attr.look_muted, 400);
            nothing.setPadding(Ui.dp(this, 12), 0, Ui.dp(this, 12), Ui.dp(this, 16));
            list.addView(nothing);
        }
        list.addView(Ui.secondary(this, R.string.browse_files, () -> startActivity(new Intent(this, FilesActivity.class))), Ui.wide(this, 12));
    }

    static String about(Context context, History.Played one) {
        String place = new Server.Folder(one.file().server(), one.file().root(), one.file().dir()).label(context);

        return one.unfinished() ? context.getString(R.string.stopped_at, clock(one.position()), clock(one.duration())) + " · " + place : place;
    }

    static String clock(long milliseconds) {
        long seconds = milliseconds / 1000;

        return seconds >= 3600 ? String.format("%d:%02d:%02d", seconds / 3600, seconds / 60 % 60, seconds % 60)
                : String.format("%d:%02d", seconds / 60, seconds % 60);
    }
}
