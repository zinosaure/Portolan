package io.github.zinosaure.portolan;

import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;

import androidx.media3.common.AudioAttributes;
import androidx.media3.common.C;
import androidx.media3.exoplayer.DefaultLoadControl;
import androidx.media3.exoplayer.ExoPlayer;
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory;
import androidx.media3.session.MediaSession;
import androidx.media3.session.MediaSessionService;

/** Keeps music going with the screen off, and gives it Android's own controls. */
public final class PlaybackService extends MediaSessionService {
    private static ExoPlayer player;
    static int screens; // showing the player, which must then outlive a service that ends
    private static PlaybackService running;
    private MediaSession session; // null once something else has taken over

    /** One player for the whole app, shared by the screen and this service. UI thread only. */
    static ExoPlayer player(Context context) {
        if (player == null) {
            Context app = context.getApplicationContext();
            player = new ExoPlayer.Builder(app)
                    .setMediaSourceFactory(new DefaultMediaSourceFactory(app).setDataSourceFactory(() -> new PieceSource(app)))
                    // Far more in advance than usual: the server is a third of a second away, and networks have holes.
                    .setLoadControl(new DefaultLoadControl.Builder().setBufferDurationsMs(60_000, 180_000, 1500, 4000)
                            .setTargetBufferBytes(96 << 20).build())
                    .setAudioAttributes(new AudioAttributes.Builder().setUsage(C.USAGE_MEDIA)
                            .setContentType(C.AUDIO_CONTENT_TYPE_MOVIE).build(), true)
                    .setHandleAudioBecomingNoisy(true)
                    .setWakeMode(C.WAKE_MODE_NETWORK)
                    .setSeekBackIncrementMs(10_000).setSeekForwardIncrementMs(30_000)
                    .build();
        }

        return player;
    }

    /** Something else plays from now on: with two sessions, Android could give the buttons of a headset to the silent one. */
    static void quit() {
        if (running != null && running.session != null) {
            running.session.release();
            running.session = null;
            running.stopSelf();
        }
    }

    @Override
    public void onCreate() {
        super.onCreate();
        running = this;
        session = session();
    }

    private MediaSession session() {
        return new MediaSession.Builder(this, player(this))
                .setSessionActivity(PendingIntent.getActivity(this, 2,
                        new Intent(this, PlayerActivity.class).putExtra("current", true), PendingIntent.FLAG_IMMUTABLE)).build();
    }

    @Override
    public MediaSession onGetSession(MediaSession.ControllerInfo caller) {
        if (session == null) {
            session = session();
        }

        // Android itself and this app: other apps have no business with what is played.
        return caller.isTrusted() || caller.getPackageName().equals(getPackageName()) ? session : null;
    }

    @Override
    public void onTaskRemoved(Intent root) {
        if (!Places.beside(root) && !player(this).isPlaying()) {
            stopSelf();
        }
    }

    @Override
    public void onDestroy() {
        running = null;

        if (session != null) {
            session.release();
        }

        if (screens == 0) {
            player.release();
            player = null;
        }
        super.onDestroy();
    }
}
