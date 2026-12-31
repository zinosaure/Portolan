package io.github.zinosaure.portolan;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.pm.ServiceInfo;
import android.graphics.drawable.Icon;
import android.media.AudioAttributes;
import android.media.AudioFocusRequest;
import android.media.AudioManager;
import android.media.MediaMetadata;
import android.media.session.MediaSession;
import android.media.session.PlaybackState;
import android.net.Uri;
import android.os.IBinder;
import android.os.SystemClock;
import android.util.Log;

import org.mozilla.geckoview.MediaSession.Feature;

import java.util.ArrayList;
import java.util.List;

/**
 * What a page of the browser plays, among the media of Android: in the notifications, on the lock screen, with the buttons of a headset.
 * It also keeps the sound going when the app is no longer in front. UI thread only.
 */
public final class WebPlayback extends Service {
    private static final String TAG = "PortolanWebPlayback", CHANNEL = "web", TOGGLE = "toggle";
    private static final int NOTE = 4;

    private static Tab tab; // the last one that played something
    private static WebPlayback running;

    private MediaSession session;
    private AudioManager audio;
    private AudioFocusRequest focus;
    private boolean focused;

    private final BroadcastReceiver unplugged = new BroadcastReceiver() {
        @Override
        public void onReceive(Context context, Intent intent) {
            pause();
        }
    };

    /** Something changed in what this tab plays. */
    static void changed(Context context, Tab one) {
        if (one.playing) {
            tab = one;
        } else if (one != tab) {
            return;
        }

        if (running != null) {
            running.tell();
        } else if (one.playing) {
            try {
                context.startForegroundService(new Intent(context, WebPlayback.class));
            } catch (IllegalStateException e) { // Android does not let an app out of sight begin
                Log.i(TAG, "not shown: " + e);
            }
        }
    }

    /** The one to come back to from the notification, or null. */
    static Tab playing() {
        return tab;
    }

    @Override
    public void onCreate() {
        super.onCreate();
        running = this;
        NotificationChannel channel = new NotificationChannel(CHANNEL, getString(R.string.channel_web), NotificationManager.IMPORTANCE_LOW);
        channel.setShowBadge(false);
        getSystemService(NotificationManager.class).createNotificationChannel(channel);
        session = new MediaSession(this, TAG);
        session.setCallback(new MediaSession.Callback() {
            @Override
            public void onPlay() {
                if (tab != null && tab.media != null) {
                    tab.media.play();
                }
            }

            @Override
            public void onPause() {
                pause();
            }

            @Override
            public void onStop() {
                pause();
            }

            @Override
            public void onSeekTo(long position) {
                if (tab != null && tab.media != null) {
                    tab.media.seekTo(position / 1000.0, false);
                }
            }

            @Override
            public void onFastForward() {
                if (tab != null && tab.media != null) {
                    tab.media.seekForward();
                }
            }

            @Override
            public void onRewind() {
                if (tab != null && tab.media != null) {
                    tab.media.seekBackward();
                }
            }

            @Override
            public void onSkipToNext() {
                if (tab != null && tab.media != null) {
                    tab.media.nextTrack();
                }
            }

            @Override
            public void onSkipToPrevious() {
                if (tab != null && tab.media != null) {
                    tab.media.previousTrack();
                }
            }
        });
        audio = getSystemService(AudioManager.class);
        focus = new AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN).setAudioAttributes(new AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_MEDIA)
                .setContentType(AudioAttributes.CONTENT_TYPE_MOVIE).build()).setOnAudioFocusChangeListener(change -> {
                    if (change == AudioManager.AUDIOFOCUS_LOSS || change == AudioManager.AUDIOFOCUS_LOSS_TRANSIENT) { // a call, another player
                        focused = false;
                        pause();
                    }
                }).build();
        registerReceiver(unplugged, new IntentFilter(AudioManager.ACTION_AUDIO_BECOMING_NOISY));
    }

    private static void pause() {
        if (tab != null && tab.media != null && tab.playing) {
            tab.media.pause();
        }
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int id) {
        if (tab == null) { // the app was started anew: nothing plays
            startForeground(NOTE, new Notification.Builder(this, CHANNEL).setSmallIcon(R.drawable.play).build(), ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PLAYBACK);
            stopSelf();

            return START_NOT_STICKY;
        }

        if (intent != null && TOGGLE.equals(intent.getAction()) && tab.media != null) {
            if (tab.playing) {
                tab.media.pause();
            } else {
                tab.media.play();
            }
        }
        startForeground(NOTE, notification(), ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PLAYBACK);
        tell();

        return START_NOT_STICKY;
    }

    private void tell() {
        if (tab == null || tab.media == null) { // closed, or the page has gone elsewhere
            tab = null;
            stopSelf();

            return;
        }

        if (tab.playing && !focused) {
            focused = audio.requestAudioFocus(focus) == AudioManager.AUDIOFOCUS_REQUEST_GRANTED;
        }
        long actions = PlaybackState.ACTION_PLAY_PAUSE | PlaybackState.ACTION_PLAY | PlaybackState.ACTION_PAUSE | PlaybackState.ACTION_STOP;

        for (long[] one : new long[][]{{Feature.SEEK_TO, PlaybackState.ACTION_SEEK_TO}, {Feature.SEEK_FORWARD, PlaybackState.ACTION_FAST_FORWARD},
                {Feature.SEEK_BACKWARD, PlaybackState.ACTION_REWIND}, {Feature.NEXT_TRACK, PlaybackState.ACTION_SKIP_TO_NEXT},
                {Feature.PREVIOUS_TRACK, PlaybackState.ACTION_SKIP_TO_PREVIOUS}}) {
            actions |= (tab.features & one[0]) != 0 ? one[1] : 0;
        }
        session.setPlaybackState(new PlaybackState.Builder().setActions(actions).setState(tab.playing ? PlaybackState.STATE_PLAYING : PlaybackState.STATE_PAUSED,
                (long) (1000 * tab.position), tab.playing ? (float) tab.rate : 0, tab.positioned == 0 ? SystemClock.elapsedRealtime() : tab.positioned).build());
        MediaMetadata.Builder about = new MediaMetadata.Builder().putString(MediaMetadata.METADATA_KEY_TITLE, title())
                .putString(MediaMetadata.METADATA_KEY_ARTIST, from());

        if (tab.duration > 0) {
            about.putLong(MediaMetadata.METADATA_KEY_DURATION, (long) (1000 * tab.duration));
        }

        if (tab.artwork != null && !tab.secret) {
            about.putBitmap(MediaMetadata.METADATA_KEY_ALBUM_ART, tab.artwork);
        }
        session.setMetadata(about.build());
        session.setActive(true);

        if (tab.playing) {
            startForeground(NOTE, notification(), ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PLAYBACK);
        } else { // may now be swiped away
            stopForeground(STOP_FOREGROUND_DETACH);
            getSystemService(NotificationManager.class).notify(NOTE, notification());
        }
    }

    /** The lock screen shows it to everyone: nothing of a private tab. */
    private String title() {
        return tab.secret ? getString(R.string.secret_tab) : !tab.playedTitle.isEmpty() ? tab.playedTitle : tab.label(this);
    }

    private String from() {
        String host = Uri.parse(tab.url).getHost();

        return tab.secret || host == null ? getString(R.string.app_name) : !tab.playedBy.isEmpty() ? tab.playedBy : host.replaceFirst("^www\\.", "");
    }

    private Notification notification() {
        List<Notification.Action> actions = new ArrayList<>();
        actions.add(new Notification.Action.Builder(Icon.createWithResource(this, tab.playing ? R.drawable.pause : R.drawable.play),
                getString(tab.playing ? R.string.pause : R.string.resume), PendingIntent.getForegroundService(this, 8, new Intent(this, WebPlayback.class).setAction(TOGGLE),
                PendingIntent.FLAG_IMMUTABLE)).build());

        return new Notification.Builder(this, CHANNEL).setSmallIcon(R.drawable.play).setContentTitle(title()).setContentText(from())
                .setContentIntent(PendingIntent.getActivity(this, 9, new Intent(this, MainActivity.class).putExtra("playing", true), PendingIntent.FLAG_IMMUTABLE))
                .setLargeIcon(tab.secret ? null : tab.artwork).setOngoing(tab.playing).setVisibility(Notification.VISIBILITY_PUBLIC)
                .setActions(actions.toArray(new Notification.Action[0]))
                .setStyle(new Notification.MediaStyle().setMediaSession(session.getSessionToken()).setShowActionsInCompactView(0)).build();
    }

    /** The app was swiped away: its pages go silent with it. */
    @Override
    public void onTaskRemoved(Intent root) {
        if (Places.beside(root)) {
            return;
        }
        pause();
        stopSelf();
    }

    @Override
    public void onDestroy() {
        running = null;
        unregisterReceiver(unplugged);
        audio.abandonAudioFocusRequest(focus);
        session.release();
        getSystemService(NotificationManager.class).cancel(NOTE);
        super.onDestroy();
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }
}
