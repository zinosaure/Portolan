package io.github.zinosaure.portolan;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.ServiceInfo;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import android.util.Log;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.stream.Collectors;

/**
 * Follows the downloads sent from this phone until they end, and says so. The server does not need it: when Android stops
 * it, or the VPN is down, the news simply waits for the next time the app opens.
 */
public final class DownloadWatcher extends Service {
    private static final String TAG = "PortolanWatcher", WATCHED = "watched", PROGRESS = "going", FINISHED = "finished";
    private static final int ONGOING = 1, GIVE_UP_AFTER = 40;

    private final Handler clock = new Handler(Looper.getMainLooper());
    private final Runnable check = this::check;
    private final Map<String, JSONArray> heard = new HashMap<>(); // server -> its jobs, in this round
    private int silent; // servers that did not answer in this round
    private NotificationManager notifications;
    private int failures;

    private static SharedPreferences saved(Context context) {
        return context.getSharedPreferences("watcher", MODE_PRIVATE);
    }

    private static Set<String> watched(Context context) {
        return new HashSet<>(saved(context).getStringSet(WATCHED, Set.of()));
    }

    /** Each is written "server/job", or "server/job#batch". */
    static void watch(Context context, Server server, String job) {
        Set<String> jobs = watched(context);
        jobs.add(server.id + "/" + job);
        saved(context).edit().putStringSet(WATCHED, jobs).apply();
        resume(context);
    }

    /** Several asked for together: their end is told once, for all. */
    static void watchAll(Context context, Server server, List<String> some) {
        if (some.size() < 4) {
            some.forEach(job -> watch(context, server, job));

            return;
        }
        Set<String> jobs = watched(context);
        some.forEach(job -> jobs.add(server.id + "/" + job + "#" + some.get(0)));
        saved(context).edit().putStringSet(WATCHED, jobs).apply();
        resume(context);
    }

    static void resume(Context context) {
        if (watched(context).isEmpty()) {
            return;
        }

        try {
            context.startForegroundService(new Intent(context, DownloadWatcher.class));
        } catch (IllegalStateException e) { // not from the background: next time, then
            Log.w(TAG, "not started", e);
        }
    }

    @Override
    public void onCreate() {
        super.onCreate();
        notifications = getSystemService(NotificationManager.class);
        createProgress(this, PROGRESS, R.string.channel_progress);
        notifications.deleteNotificationChannel("progress"); // was among the silent ones, that some phones hide
        notifications.createNotificationChannel(new NotificationChannel(FINISHED,
                getString(R.string.channel_finished), NotificationManager.IMPORTANCE_DEFAULT));
    }

    /** In sight like the others, but without a sound. */
    static void createProgress(Context context, String id, int name) {
        NotificationChannel channel = new NotificationChannel(id, context.getString(name), NotificationManager.IMPORTANCE_DEFAULT);
        channel.setSound(null, null);
        channel.enableVibration(false);
        channel.setShowBadge(false);
        context.getSystemService(NotificationManager.class).createNotificationChannel(channel);
    }

    /** Shown at once and all the while: Android would otherwise wait ten seconds, enough for a download to end. */
    static Notification.Builder ongoing(Context context, String channel, long received, long size) {
        Notification.Builder builder = new Notification.Builder(context, channel).setSmallIcon(R.drawable.transfers)
                .setProgress(1000, size > 0 ? (int) (1000 * received / size) : 0, size == 0)
                .setOngoing(true).setOnlyAlertOnce(true).setCategory(Notification.CATEGORY_PROGRESS);

        if (Build.VERSION.SDK_INT >= 31) {
            builder.setForegroundServiceBehavior(Notification.FOREGROUND_SERVICE_IMMEDIATE);
        }

        if (Build.VERSION.SDK_INT >= 36) { // followed at the top of the screen, where the phone knows how
            Bundle live = new Bundle();
            live.putBoolean("android.requestPromotedOngoing", true);
            builder.addExtras(live);

            if (size > 0) {
                builder.setShortCriticalText(context.getString(R.string.percent, 100 * received / size));
            }
        }

        return builder;
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int id) {
        startForeground(ONGOING, ongoing(this, PROGRESS, 0, 0).setContentTitle(getString(R.string.on_the_pc))
                .setContentText(getString(R.string.following)).setContentIntent(list()).build(), ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC);
        failures = 0;
        clock.removeCallbacks(check);
        check();

        return START_NOT_STICKY;
    }

    /** Asks every server that has something to follow, and goes on once all have answered, or not. */
    private void check() {
        Set<String> asked = watched(this).stream().map(one -> one.substring(0, one.indexOf('/'))).collect(Collectors.toSet());
        heard.clear();
        silent = 0;

        if (asked.isEmpty()) {
            stopSelf();

            return;
        }

        for (String id : asked) {
            Server.of(this, id).<JSONArray>call("jobs", new JSONObject(), jobs -> {
                heard.put(id, jobs);
                gather(asked.size());
            }, error -> {
                silent++;
                gather(asked.size());
            });
        }
    }

    private void gather(int asked) {
        if (heard.size() + silent < asked) {
            return;
        }

        failures = silent == 0 ? 0 : failures + 1;

        if (!heard.isEmpty()) {
            update();
        } else if (failures >= GIVE_UP_AFTER) {
            stopSelf();
        } else {
            clock.postDelayed(check, 15_000);
        }
    }

    private void update() {
        Set<String> left = watched(this), gone = new HashSet<>();
        Map<String, String> batches = new HashMap<>(); // "server/job" -> what it was asked for with

        for (String one : left) {
            String[] parts = one.split("#");
            gone.add(parts[0]);
            batches.put(parts[0], parts.length > 1 ? parts[1] : "");
        }
        Map<String, int[]> ended = new HashMap<>(); // batch -> how many are done, and how many failed
        gone.removeIf(one -> !heard.containsKey(one.substring(0, one.indexOf('/')))); // no news is not gone
        List<JSONObject> going = new ArrayList<>();

        for (Map.Entry<String, JSONArray> one : heard.entrySet()) {
            for (int i = 0; i < one.getValue().length(); i++) {
                JSONObject job = one.getValue().optJSONObject(i);
                String id = one.getKey() + "/" + job.optString("id");

                if (!gone.remove(id)) {
                    continue;
                }

                String state = job.optString("state"), batch = batches.get(id);

                if (!batch.isEmpty() && (state.equals("done") || state.equals("failed"))) {
                    left.remove(id + "#" + batch);
                    ended.computeIfAbsent(one.getKey() + "/" + batch, none -> new int[2])[state.equals("done") ? 0 : 1]++;
                    continue;
                }

                switch (state) {
                    case "done" -> {
                        left.remove(id);
                        tell(id, getString(DownloadsActivity.ended(job, true)), job.optString("name"));
                    }
                    case "failed" -> {
                        left.remove(id);
                        tell(id, getString(DownloadsActivity.ended(job, false)), job.optString("name") + ": " + job.optString("error"));
                    }
                    case "running", "queued" -> going.add(job);
                    default -> { // paused: kept for later, but not worth staying awake
                    }
                }
            }
        }
        left.removeIf(one -> gone.contains(one.split("#")[0])); // taken off the server's list
        SharedPreferences.Editor edit = saved(this).edit().putStringSet(WATCHED, left);
        ended.forEach((batch, count) -> {
            int done = saved(this).getInt("done " + batch, 0) + count[0], failed = saved(this).getInt("failed " + batch, 0) + count[1];
            String server = batch.substring(0, batch.indexOf('/')), number = "#" + batch.substring(batch.indexOf('/') + 1);

            if (left.stream().anyMatch(one -> one.startsWith(server + "/") && one.endsWith(number))) {
                edit.putInt("done " + batch, done).putInt("failed " + batch, failed);

                return;
            }
            edit.remove("done " + batch).remove("failed " + batch);
            tell(batch, getString(failed == 0 ? R.string.finished : R.string.finished_some), getResources().getQuantityString(R.plurals.elements, done, done)
                    + (failed == 0 ? "" : ", " + getResources().getQuantityString(R.plurals.failed_files, failed, failed)));
        });
        edit.apply();

        if (going.isEmpty() && (silent == 0 || failures >= GIVE_UP_AFTER)) {
            stopSelf();

            return;
        }

        if (!going.isEmpty()) {
            notifications.notify(ONGOING, tell(going));
        }
        clock.postDelayed(check, going.isEmpty() ? 15_000 : 2000);
    }

    /** One file by its name, several by their number and a line each. */
    private Notification tell(List<JSONObject> going) {
        long received = 0, size = 0;
        boolean sized = true;
        List<String> lines = new ArrayList<>();

        for (JSONObject job : going) {
            received += job.optLong("received");
            size += job.optLong("size");
            sized &= job.optLong("size") > 0;
            String part = job.optLong("size") > 0 ? getString(R.string.percent, DownloadsActivity.thousandths(job) / 10) + ", " : "";
            lines.add(going.size() == 1 ? part + DownloadsActivity.describe(this, job) : part + job.optString("name"));
        }
        String title = going.size() == 1 ? going.get(0).optString("name") : getResources().getQuantityString(R.plurals.going, going.size(), going.size());
        String all = String.join("\n", lines);

        if (going.size() == 1 && sized) { // all is copied, and it is being checked: the bar tells that
            received = DownloadsActivity.thousandths(going.get(0));
            size = 1000;
        }

        return ongoing(this, PROGRESS, received, sized ? size : 0).setContentTitle(title).setContentText(lines.get(0))
                .setStyle(new Notification.BigTextStyle().bigText(all)).setContentIntent(list()).build();
    }

    private void tell(String id, String title, String text) {
        if (!notifications.areNotificationsEnabled()) { // better than nothing, for whoever is looking
            Toast.makeText(this, title + "\n" + text, Toast.LENGTH_LONG).show();

            return;
        }
        notifications.notify(id, 0, new Notification.Builder(this, FINISHED).setSmallIcon(R.drawable.transfers)
                .setContentTitle(title).setContentText(text).setStyle(new Notification.BigTextStyle().bigText(text))
                .setAutoCancel(true).setContentIntent(list(id.substring(0, id.indexOf('/')))).build());
    }

    private PendingIntent list() {
        return list("");
    }

    /** The downloads of this server, or of the current one. */
    private PendingIntent list(String server) {
        return PendingIntent.getActivity(this, 0, new Intent(this, DownloadsActivity.class).setData(Uri.fromParts("downloads", server, null)).putExtra("server", server),
                PendingIntent.FLAG_IMMUTABLE);
    }

    /** Android allows six hours a day. */
    @Override
    public void onTimeout(int id, int type) {
        stopSelf();
    }

    @Override
    public void onDestroy() {
        clock.removeCallbacks(check);
        super.onDestroy();
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }
}
