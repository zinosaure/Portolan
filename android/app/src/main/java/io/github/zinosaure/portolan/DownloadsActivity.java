package io.github.zinosaure.portolan;

import android.Manifest;
import android.app.NotificationManager;
import android.content.ActivityNotFoundException;
import android.content.Context;
import android.content.Intent;
import android.content.res.ColorStateList;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.provider.DocumentsContract;
import android.provider.Settings;
import android.text.format.Formatter;
import android.util.Log;
import android.view.View;
import android.view.ViewGroup;
import android.widget.BaseAdapter;
import android.widget.LinearLayout;
import android.widget.ListView;
import android.widget.ProgressBar;
import android.widget.TextView;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.FileNotFoundException;
import java.util.ArrayList;
import java.util.List;
import java.util.Set;

/** What this phone sends and receives, then the downloads and copies of the server, refreshed while on screen. */
public final class DownloadsActivity extends BaseActivity {
    private final Handler clock = new Handler(Looper.getMainLooper());
    private final Runnable refresh = this::refresh;
    private Server server;
    private JSONArray jobs = new JSONArray(); // of the server
    private final List<Object> shown = new ArrayList<>(); // a heading, or a JSONObject
    private Ui.Header header;
    private Ui.Row silent; // while Android keeps the notifications to itself
    private Rows rows;
    private boolean visible;

    @Override
    Places part() {
        return Places.TRANSFERS;
    }

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        String wanted = getIntent().getStringExtra("server"); // from a notification
        server = wanted == null || wanted.isEmpty() ? new Server(this) : Server.of(this, wanted);
        header = new Ui.Header(this, getString(R.string.downloads));
        header.action(R.drawable.broom, R.string.clear_finished, this::clearFinished);
        rows = new Rows();
        ListView list = new ListView(this);
        list.setDivider(null);
        list.setAdapter(rows);
        list.setSelector(android.R.color.transparent);

        silent = new Ui.Row(this).fill(R.drawable.bell, getString(R.string.tell_me), getString(R.string.tell_me_about)).tap(this::askToTell);
        silent.detail.setSingleLine(false);
        LinearLayout card = Ui.card(this);
        card.addView(silent);
        LinearLayout.LayoutParams around = new LinearLayout.LayoutParams(-1, -2);
        around.setMargins(Ui.dp(this, 16), Ui.dp(this, 4), Ui.dp(this, 16), Ui.dp(this, 6));

        LinearLayout root = Ui.column(this);
        root.setFitsSystemWindows(true);
        root.addView(header);
        root.addView(card, around);
        root.addView(list, new LinearLayout.LayoutParams(-1, 0, 1));
        Ui.addNavigation(this, root, Places.TRANSFERS);
        setContentView(root);
    }

    @Override
    protected void onStart() {
        super.onStart();
        visible = true;
        ((View) silent.getParent()).setVisibility(getSystemService(NotificationManager.class).areNotificationsEnabled() ? View.GONE : View.VISIBLE);
        refresh();
    }

    /** Android asks twice at most. After that, only its settings can. */
    private void askToTell() {
        if (Build.VERSION.SDK_INT >= 33 && (shouldShowRequestPermissionRationale(Manifest.permission.POST_NOTIFICATIONS)
                || !getSharedPreferences("asked", MODE_PRIVATE).getBoolean("notifications", false))) {
            getSharedPreferences("asked", MODE_PRIVATE).edit().putBoolean("notifications", true).apply();
            requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS}, 0);
        } else {
            startActivity(new Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS).putExtra(Settings.EXTRA_APP_PACKAGE, getPackageName()));
        }
    }

    @Override
    public void onRequestPermissionsResult(int code, String[] permissions, int[] results) {
        super.onRequestPermissionsResult(code, permissions, results);
        ((View) silent.getParent()).setVisibility(getSystemService(NotificationManager.class).areNotificationsEnabled() ? View.GONE : View.VISIBLE);
    }

    @Override
    protected void onStop() {
        super.onStop();
        visible = false;
        clock.removeCallbacks(refresh);
    }

    private void refresh() {
        clock.removeCallbacks(refresh);
        show();

        if (!server.paired()) {
            header.say(shown.isEmpty() ? getString(R.string.no_downloads) : "");
            again();

            return;
        }
        server.<JSONArray>call("jobs", new JSONObject(), found -> {
            jobs = found;
            show();
            header.say(shown.isEmpty() ? getString(R.string.no_downloads) : "");
            again();
        }, error -> {
            header.say(error);
            again();
        });
    }

    /** This phone first. The headings only help when there are two lists. */
    private void show() {
        List<JSONObject> here = Exchanges.list(this);
        shown.clear();

        if (!here.isEmpty() && jobs.length() > 0) {
            shown.add(getString(R.string.this_phone));
        }
        shown.addAll(here);

        if (!here.isEmpty() && jobs.length() > 0) {
            shown.add(server.name());
        }

        for (int i = 0; i < jobs.length(); i++) {
            shown.add(jobs.optJSONObject(i));
        }
        rows.notifyDataSetChanged();
    }

    private static boolean here(JSONObject job) {
        return job.optBoolean("here");
    }

    private void open(JSONObject job, String action) {
        Uri file = Uri.parse(job.optString("uri"));
        Intent intent = new Intent(action).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);

        if (action.equals(Intent.ACTION_SEND)) {
            intent.setType(job.optString("type")).putExtra(Intent.EXTRA_STREAM, file);
        } else {
            intent.setDataAndType(file, job.optString("type"));
        }

        try {
            startActivity(action.equals(Intent.ACTION_SEND) ? Intent.createChooser(intent, null) : intent);
        } catch (ActivityNotFoundException e) {
            Toast.makeText(this, R.string.no_app, Toast.LENGTH_LONG).show();
        }
    }

    /** For good: there is no trash on a phone. */
    private void delete(JSONObject job) {
        Sheet.confirm(this, getString(R.string.purge_question), job.optString("name"), R.string.delete, () -> {
            Uri file = Uri.parse(job.optString("uri"));

            try {
                if (DocumentsContract.isDocumentUri(this, file)) {
                    DocumentsContract.deleteDocument(getContentResolver(), file);
                } else {
                    getContentResolver().delete(file, null, null);
                }
            } catch (FileNotFoundException | RuntimeException e) { // gone already, or its folder is out of reach
                Log.i("PortolanExchanges", "not deleted: " + e);
            }
            Exchanges.remove(this, job.optString("id"));
            refresh();
        });
    }

    private void actionsHere(JSONObject job) {
        String id = job.optString("id"), state = job.optString("state");
        Sheet sheet = new Sheet(this).head(icon(job), job.optString("name"), way(this, job));

        if (job.has("error")) {
            sheet.text(job.optString("error"));
        }

        if (state.equals("done") && !job.optString("uri").isEmpty()) {
            sheet.tile(R.drawable.open, R.string.open, () -> open(job, Intent.ACTION_VIEW));
            sheet.tile(R.drawable.share, R.string.share, () -> open(job, Intent.ACTION_SEND));
        }

        if (state.equals("failed") && PhoneTransfers.canRetry(job)) {
            sheet.tile(R.drawable.play, R.string.try_again, () -> {
                PhoneTransfers.retry(this, id);
                refresh();
            });
        }

        if (Exchanges.going(job)) {
            sheet.danger(R.drawable.close, R.string.abandon, () -> leave(job));
        } else {
            sheet.tile(R.drawable.close, R.string.forget, () -> leave(job));
        }

        if (state.equals("done") && !job.optString("uri").isEmpty()) {
            sheet.danger(R.drawable.trash, R.string.delete, () -> delete(job));
        }
        sheet.show();
    }

    /** "Vers ce téléphone : Films", or to the server. */
    private static String way(Context context, JSONObject job) {
        return context.getString(job.optString("way").equals(Exchanges.UP) ? R.string.sent_into : R.string.received_into, job.optString("where"));
    }

    private void again() {
        clock.removeCallbacks(refresh);

        if (visible) {
            clock.postDelayed(refresh, 1500);
        }
    }

    private void actions(JSONObject job) {
        String state = job.optString("state");
        boolean going = state.equals("running") || state.equals("queued"), done = state.equals("done");
        boolean whole = Set.of("zip", "extract").contains(job.optString("kind")); // these start over, a pause would only lose time
        boolean binned = job.optString("kind").equals("trash");
        Server.Folder folder = server.folder(job.optString("root"), job.optString("dir"));
        Sheet sheet = new Sheet(this).head(icon(job), job.optString("name"), binned ? getString(R.string.trash) : getString(R.string.into, folder.label(this)));

        if (job.has("error")) {
            sheet.text(job.optString("error"));
        }

        if (going && !whole) {
            sheet.tile(R.drawable.pause, R.string.pause, () -> act("pause", job));
        }

        if (!going && !done) {
            sheet.tile(R.drawable.play, state.equals("failed") ? R.string.try_again : R.string.resume, () -> act("resume", job));
        }

        if (binned) {
            sheet.tile(R.drawable.trash, R.string.trash, () -> FilesActivity.trash(this));
        } else {
            sheet.tile(R.drawable.folder, R.string.see_folder, () -> FilesActivity.open(this, folder));
        }

        if (done) {
            sheet.tile(R.drawable.close, R.string.forget, () -> act("remove", job));
        } else {
            sheet.danger(R.drawable.trash, R.string.abandon, () -> leave(job));
        }
        sheet.show();
    }

    /** Off the list at once when it is finished. Otherwise what is there already would be lost. */
    private void leave(JSONObject job) {
        if (here(job)) {
            if (!Exchanges.going(job)) {
                Exchanges.remove(this, job.optString("id"));
                refresh();

                return;
            }
            Sheet.confirm(this, getString(R.string.abandon_question), job.optString("name"), R.string.abandon, () -> {
                PhoneTransfers.cancel(this, job.optString("id"));
                refresh();
            });

            return;
        }

        if (job.optString("state").equals("done")) {
            act("remove", job);
        } else {
            Sheet.confirm(this, getString(R.string.abandon_question), job.optString("name"), R.string.abandon, () -> act("remove", job));
        }
    }

    /** Off the list; the files stay. */
    private void clearFinished() {
        for (JSONObject one : Exchanges.list(this)) {
            if (one.optString("state").equals("done")) {
                Exchanges.remove(this, one.optString("id"));
            }
        }

        for (int i = 0; i < jobs.length(); i++) {
            if (jobs.optJSONObject(i).optString("state").equals("done")) {
                act("remove", jobs.optJSONObject(i));
            }
        }
        refresh();
    }

    private void act(String op, JSONObject job) {
        try {
            server.call(op, new JSONObject().put("job", job.optString("id")), nothing -> {
                        if (op.equals("resume")) {
                            DownloadWatcher.watch(this, server, job.optString("id"));
                        }
                        refresh();
                    },
                    error -> Toast.makeText(this, error, Toast.LENGTH_LONG).show());
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
    }

    static String describe(Context context, JSONObject job) {
        if (job.optBoolean("percent") && Exchanges.going(job)) {
            return context.getString(R.string.percent, job.optLong("received"));
        }
        String received = Formatter.formatShortFileSize(context, job.optLong("received"));
        String size = Formatter.formatShortFileSize(context, job.optLong("size"));
        String progress = job.optLong("size") > 0 ? context.getString(R.string.progress, received, size) : received;
        String kind = switch (job.optString("kind")) {
            case "copy" -> context.getString(R.string.kind_copy) + " ";
            case "move" -> context.getString(R.string.kind_move) + " ";
            case "zip" -> context.getString(R.string.kind_zip) + " ";
            case "app" -> context.getString(R.string.kind_app) + " ";
            case "extract" -> context.getString(R.string.kind_extract) + " ";
            case "trash" -> context.getString(R.string.kind_trash) + " ";
            case "restore" -> context.getString(R.string.kind_restore) + " ";
            case "video" -> context.getString(R.string.kind_video) + " ";
            case "sound" -> context.getString(R.string.kind_sound) + " ";
            default -> "";
        };

        return kind + switch (job.optString("state")) {
            case "queued" -> context.getString(R.string.state_queued);
            case "running" -> job.optInt("joining") < 0 ? context.getString(R.string.state_joining)
                    : job.optInt("joining") > 0 ? context.getString(R.string.state_joining_at, job.optInt("joining"))
                    : job.optInt("checking") > 0 ? context.getString(R.string.state_checking, job.optInt("checking"))
                    + left(context, job.optLong("size") * (100 - job.optInt("checking")) / 100, job.optLong("speed"))
                    : context.getString(job.optBoolean("sending") ? R.string.state_sending : R.string.state_running, progress,
                    Formatter.formatShortFileSize(context, job.optLong("speed")))
                    + left(context, job.optLong("size") - job.optLong("received"), job.optLong("speed"));
            case "paused" -> context.getString(R.string.state_paused, progress);
            case "done" -> context.getString(R.string.state_done, received);
            default -> context.getString(R.string.state_failed, job.optString("error"));
        };
    }

    /** ", encore 40 s", ", encore 12 min", or nothing when there is no telling. Rounded as much as the estimate deserves. */
    static String left(Context context, long bytes, long speed) {
        if (bytes <= 0 || speed <= 0) {
            return "";
        }
        long seconds = Math.max(1, (bytes + speed - 1) / speed), minutes = (seconds + 59) / 60;

        if (minutes > 48 * 60) {
            return "";
        }

        if (seconds < 60) {
            return context.getString(R.string.left_seconds, seconds <= 10 ? seconds : Math.min(55, (seconds + 4) / 5 * 5));
        }

        if (seconds < 10 * 60) {
            long rounded = (seconds + 9) / 10 * 10;

            return rounded % 60 == 0 ? context.getString(R.string.left_minutes, rounded / 60) : context.getString(R.string.left_both, rounded / 60, rounded % 60);
        }

        if (minutes < 60) {
            return context.getString(R.string.left_minutes, minutes);
        }
        long rounded = (minutes + 2) / 5 * 5;

        return context.getString(R.string.left_hours, rounded / 60, rounded % 60);
    }

    private static int icon(JSONObject job) {
        if (job.optString("state").equals("done")) {
            return R.drawable.check;
        }

        if (here(job)) {
            return job.optString("way").equals(Exchanges.UP) ? R.drawable.upload : R.drawable.phone;
        }

        return switch (job.optString("kind")) {
            case "copy" -> R.drawable.copy;
            case "move" -> R.drawable.cut;
            case "zip" -> R.drawable.archive;
            case "app" -> R.drawable.pc;
            case "extract" -> R.drawable.extract;
            case "trash" -> R.drawable.trash;
            case "restore" -> R.drawable.refresh;
            case "video" -> R.drawable.video;
            case "sound" -> R.drawable.music;
            default -> R.drawable.download;
        };
    }

    /** What to say of a job that has ended. Not everything is a download. */
    static int ended(JSONObject job, boolean well) {
        return switch (job.optString("kind")) {
            case "copy" -> well ? R.string.done_copy : R.string.failed_copy;
            case "move" -> well ? R.string.done_move : R.string.failed_move;
            case "zip" -> well ? R.string.done_zip : R.string.failed_zip;
            case "app" -> well ? R.string.done_app : R.string.failed_app;
            case "extract" -> well ? R.string.done_extract : R.string.failed_extract;
            case "trash" -> well ? R.string.done_trash : R.string.failed_trash;
            case "restore" -> well ? R.string.done_restore : R.string.failed_restore;
            case "video" -> well ? R.string.done_video : R.string.failed;
            case "sound" -> well ? R.string.done_sound : R.string.failed;
            default -> well ? R.string.finished : R.string.failed;
        };
    }

    static int thousandths(JSONObject job) {
        if (job.optInt("joining") > 0) {
            return 10 * job.optInt("joining");
        }

        if (job.optInt("checking") > 0) {
            return 10 * job.optInt("checking");
        }

        return (int) (1000 * job.optLong("received") / Math.max(1, job.optLong("size")));
    }

    static ProgressBar bar(Context context) {
        ProgressBar bar = new ProgressBar(context, null, android.R.attr.progressBarStyleHorizontal);
        bar.setMax(1000);
        bar.setProgressTintList(ColorStateList.valueOf(Look.color(context, R.attr.look_accent)));
        bar.setIndeterminateTintList(ColorStateList.valueOf(Look.color(context, R.attr.look_accent)));

        return bar;
    }

    private final class Rows extends BaseAdapter {
        @Override
        public int getCount() {
            return shown.size();
        }

        @Override
        public Object getItem(int i) {
            return shown.get(i);
        }

        @Override
        public long getItemId(int i) {
            return i;
        }

        @Override
        public int getViewTypeCount() {
            return 2;
        }

        @Override
        public int getItemViewType(int i) {
            return shown.get(i) instanceof String ? 0 : 1;
        }

        @Override
        public boolean isEnabled(int i) {
            return false; // the cards answer by themselves
        }

        @Override
        public View getView(int i, View reused, ViewGroup parent) {
            DownloadsActivity activity = DownloadsActivity.this;

            if (shown.get(i) instanceof String heading) {
                TextView text = Ui.text(activity, heading, 14, R.attr.look_accent, 700);
                text.setAccessibilityHeading(true);
                text.setPadding(Ui.dp(activity, 20), Ui.dp(activity, i == 0 ? 4 : 18), Ui.dp(activity, 20), Ui.dp(activity, 6));

                return text;
            }
            Ui.Item item = reused instanceof Ui.Item again ? again : new Ui.Item(activity);
            JSONObject job = (JSONObject) shown.get(i);
            String state = job.optString("state");
            boolean done = state.equals("done"), over = done || here(job) && state.equals("failed");
            String about = describe(activity, job);
            item.fill(icon(job), null, job.optString("name"), here(job) ? way(activity, job) + "\n" + about : about, false,
                    () -> {
                        if (here(job)) {
                            actionsHere(job);
                        } else {
                            actions(job);
                        }
                    }).end(R.drawable.close, over ? R.string.forget : R.string.abandon, () -> leave(job));

            if (state.equals("failed")) {
                item.detail.setTextColor(Look.color(activity, R.attr.look_warn));
            }

            if (!over) {
                item.gauge(thousandths(job) / 1000.0);
            }

            return item;
        }
    }
}
