package io.github.zinosaure.portolan;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.graphics.drawable.Icon;
import android.media.MediaMetadata;
import android.media.VolumeProvider;
import android.media.session.MediaSession;
import android.media.session.PlaybackState;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import android.os.SystemClock;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/** What a television plays for this phone. The server sends it the film: here there is only what to press. UI thread only. */
public final class CastService extends Service {
    private static final String CHANNEL = "cast", TOGGLE = "toggle", STOP = "stop";
    private static final int NOTE = 5;

    /** What was asked for, before the service is there. */
    private record Order(RemoteFile file, String device, String host, int port, JSONObject media, double from, String ticket) {
    }

    private static Order next;
    private static CastService running;
    private static Runnable watcher; // the screen, when it is open

    private final Handler ui = new Handler(Looper.getMainLooper());
    private final Runnable remember = this::remember;
    private Order order;
    private Cast cast;
    private MediaSession session;
    private History history;
    private VolumeProvider loudness;
    private String state = "";
    private double at, length, level = 1;
    private long told; // when it said where it was

    /** Ticket is what the server answered to "cast". */
    static void start(Context context, RemoteFile file, String device, String host, int port, JSONObject ticket, JSONArray names, double from) {
        String local = Server.of(context, file.server()).local();
        JSONArray tracks = new JSONArray();

        try {
            JSONArray subtitles = ticket.optJSONArray("subtitles");

            for (int i = 0; subtitles != null && i < subtitles.length(); i++) {
                tracks.put(new JSONObject().put("trackId", i + 1).put("type", "TEXT").put("subtype", "SUBTITLES").put("trackContentType", "text/vtt")
                        .put("trackContentId", local + subtitles.getString(i)).put("name", names.optString(i)).put("language", "und"));
            }
            JSONObject media = new JSONObject().put("contentId", local + ticket.getString("path")).put("contentType", ticket.getString("type"))
                    .put("streamType", "BUFFERED").put("duration", ticket.optDouble("duration")).put("tracks", tracks)
                    .put("metadata", new JSONObject().put("metadataType", 0).put("title", file.stem()));
            next = new Order(file, device, host, port, media, from, ticket.getString("ticket"));
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
        context.startForegroundService(new Intent(context, CastService.class));
    }

    static CastService running() {
        return running;
    }

    static void watch(Runnable changed) {
        watcher = changed;
    }

    RemoteFile file() {
        return order == null ? null : order.file;
    }

    String device() {
        return order.device;
    }

    boolean ready() {
        return !state.isEmpty();
    }

    boolean playing() {
        return state.equals("PLAYING");
    }

    boolean waiting() {
        return state.isEmpty() || state.equals("BUFFERING") || state.equals("LOADING");
    }

    double length() {
        return length;
    }

    double level() {
        return level;
    }

    /** By now: it only says so when something changes. */
    double at() {
        double now = at + (playing() ? (SystemClock.elapsedRealtime() - told) / 1000.0 : 0);

        return length > 0 ? Math.min(length, now) : now;
    }

    void toggle() {
        if (playing()) {
            cast.pause();
        } else {
            cast.play();
        }
    }

    void seek(double to) {
        at = Math.max(0, length > 0 ? Math.min(to, length - 1) : to);
        told = SystemClock.elapsedRealtime();
        cast.seek(at);
        tell();
    }

    void volume(double to) {
        level = Math.max(0, Math.min(1, to));
        cast.volume(level);
    }

    void stop() {
        cast.stop();
    }

    @Override
    public void onCreate() {
        super.onCreate();
        running = this;
        PlaybackService.quit();
        history = new History(this);
        NotificationChannel channel = new NotificationChannel(CHANNEL, getString(R.string.channel_cast), NotificationManager.IMPORTANCE_LOW);
        channel.setShowBadge(false);
        getSystemService(NotificationManager.class).createNotificationChannel(channel);
        session = new MediaSession(this, "PortolanCast");
        session.setCallback(new MediaSession.Callback() {
            @Override
            public void onPlay() {
                cast.play();
            }

            @Override
            public void onPause() {
                cast.pause();
            }

            @Override
            public void onStop() {
                cast.stop();
            }

            @Override
            public void onSeekTo(long to) {
                seek(to / 1000.0);
            }

            @Override
            public void onFastForward() {
                seek(at() + 30);
            }

            @Override
            public void onRewind() {
                seek(at() - 10);
            }
        });
        loudness = new VolumeProvider(VolumeProvider.VOLUME_CONTROL_ABSOLUTE, 20, 20) { // the keys at the side of the phone
            @Override
            public void onSetVolumeTo(int to) {
                volume(to / 20.0);
            }

            @Override
            public void onAdjustVolume(int by) {
                volume(level + by / 20.0);
            }
        };
        session.setPlaybackToRemote(loudness);
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int id) {
        if (next != null) {
            if (order != null) {
                Cast before = cast;
                new Thread(before::close).start();
                leave();
            }
            order = next;
            next = null;
            state = "";
            at = order.from;
            length = 0;
            told = SystemClock.elapsedRealtime();
            current = new Mine();
            cast = new Cast(order.host, order.port, order.media, order.from, current);
            cast.start();
            ui.removeCallbacks(remember);
            ui.postDelayed(remember, 5000);
        }

        if (order == null) {
            startForeground(NOTE, new Notification.Builder(this, CHANNEL).setSmallIcon(R.drawable.cast).build(), ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PLAYBACK);
            stopSelf();

            return START_NOT_STICKY;
        }
        startForeground(NOTE, notification(), ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PLAYBACK);

        if (TOGGLE.equals(intent.getAction())) {
            toggle();
        } else if (STOP.equals(intent.getAction())) {
            stop();
        }
        tell();

        return START_NOT_STICKY;
    }

    private Mine current;

    /** Hears one television, on the UI thread, until another one takes its place. */
    private final class Mine implements Cast.Listener {
        private void later(Runnable what) {
            ui.post(() -> {
                if (current == this) {
                    what.run();
                }
            });
        }

        @Override
        public void status(String now, double where, double total) {
            later(() -> CastService.this.status(now, where, total));
        }

        @Override
        public void volume(double now) {
            later(() -> heard(now));
        }

        @Override
        public void ended(String why) {
            later(() -> CastService.this.ended(why));
        }
    }

    private void status(String now, double where, double total) {
        state = now;
        at = where;
        length = total > 0 ? total : length;
        told = SystemClock.elapsedRealtime();
        tell();
    }

    private void heard(double now) {
        level = now;
        loudness.setCurrentVolume((int) Math.round(20 * now));
        tell();
    }

    private void ended(String why) {
        if (why != null) {
            Toast.makeText(this, getString(why.equals(Cast.Problem.REFUSED.name()) ? R.string.cast_refused : R.string.cast_lost, order.device), Toast.LENGTH_LONG).show();
        }
        keep();
        leave();
        stopSelf();
    }

    /** The server stops sending, and converting. */
    private void leave() {
        try {
            Server.of(this, order.file.server()).call("uncast", new JSONObject().put("ticket", order.ticket), done -> { }, error -> { });
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
    }

    private void remember() {
        keep();

        if (playing()) {
            cast.refresh(); // two clocks never quite agree
        }
        ui.postDelayed(remember, 15_000);
    }

    /** As the player of the phone does: short films, and the last moments, start over. */
    private void keep() {
        if (length > 5 * 60 && ready()) {
            history.put(order.file, at() < 30 || at() > length * 0.95 ? 0 : (long) (1000 * at()), (long) (1000 * length));
        }
    }

    private void tell() {
        if (order == null) {
            return;
        }
        session.setMetadata(new MediaMetadata.Builder().putString(MediaMetadata.METADATA_KEY_TITLE, order.file.stem())
                .putString(MediaMetadata.METADATA_KEY_ARTIST, getString(R.string.cast_on, order.device)).putLong(MediaMetadata.METADATA_KEY_DURATION, (long) (1000 * length)).build());
        session.setPlaybackState(new PlaybackState.Builder().setActions(PlaybackState.ACTION_PLAY_PAUSE | PlaybackState.ACTION_PLAY | PlaybackState.ACTION_PAUSE
                        | PlaybackState.ACTION_STOP | PlaybackState.ACTION_SEEK_TO | PlaybackState.ACTION_FAST_FORWARD | PlaybackState.ACTION_REWIND)
                .setState(waiting() ? PlaybackState.STATE_BUFFERING : playing() ? PlaybackState.STATE_PLAYING : PlaybackState.STATE_PAUSED, (long) (1000 * at()), playing() ? 1 : 0).build());
        session.setActive(true);
        getSystemService(NotificationManager.class).notify(NOTE, notification());

        if (watcher != null) {
            watcher.run();
        }
    }

    private Notification notification() {
        return new Notification.Builder(this, CHANNEL).setSmallIcon(R.drawable.cast).setContentTitle(order.file.stem()).setContentText(getString(R.string.cast_on, order.device))
                .setContentIntent(PendingIntent.getActivity(this, 10, new Intent(this, CastActivity.class), PendingIntent.FLAG_IMMUTABLE)).setOngoing(true)
                .setVisibility(Notification.VISIBILITY_PUBLIC)
                .setActions(action(playing() ? R.drawable.pause : R.drawable.play, playing() ? R.string.pause : R.string.resume, TOGGLE, 11),
                        action(R.drawable.close, R.string.cast_stop, STOP, 12))
                .setStyle(new Notification.MediaStyle().setMediaSession(session.getSessionToken()).setShowActionsInCompactView(0, 1)).build();
    }

    private Notification.Action action(int icon, int label, String what, int code) {
        return new Notification.Action.Builder(Icon.createWithResource(this, icon), getString(label),
                PendingIntent.getForegroundService(this, code, new Intent(this, CastService.class).setAction(what), PendingIntent.FLAG_IMMUTABLE)).build();
    }

    @Override
    public void onDestroy() {
        running = null;
        ui.removeCallbacksAndMessages(null);
        session.release();
        getSystemService(NotificationManager.class).cancel(NOTE);

        if (watcher != null) {
            watcher.run();
        }
        super.onDestroy();
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }
}
