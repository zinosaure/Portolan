package io.github.zinosaure.portolan;

import android.animation.LayoutTransition;
import android.app.PictureInPictureParams;
import android.content.ComponentName;
import android.content.Intent;
import android.content.pm.ActivityInfo;
import android.content.res.ColorStateList;
import android.content.res.Configuration;
import android.graphics.Color;
import android.graphics.Insets;
import android.graphics.Rect;
import android.graphics.drawable.ColorDrawable;
import android.graphics.drawable.GradientDrawable;
import android.net.Uri;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.text.TextUtils;
import android.util.Log;
import android.util.Rational;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.view.WindowInsets;
import android.view.WindowInsetsController;
import android.view.WindowManager;
import android.view.accessibility.AccessibilityEvent;
import android.widget.ImageButton;
import android.widget.LinearLayout;
import android.widget.TextView;
import android.widget.FrameLayout;
import android.widget.Toast;

import androidx.media3.common.C;
import androidx.media3.common.MediaItem;
import androidx.media3.common.MediaMetadata;
import androidx.media3.common.MimeTypes;
import androidx.media3.common.PlaybackException;
import androidx.media3.common.Player;
import androidx.media3.common.Tracks;
import androidx.media3.common.VideoSize;
import androidx.media3.exoplayer.ExoPlayer;
import androidx.media3.session.MediaController;
import androidx.media3.session.SessionToken;
import androidx.media3.ui.AspectRatioFrameLayout;
import androidx.media3.ui.PlayerControlView;
import androidx.media3.ui.PlayerView;

import com.google.common.util.concurrent.ListenableFuture;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.IOException;
import java.util.ArrayList;
import java.util.List;

/** Plays a file of the server as it comes, converted there when the phone cannot read it or the network cannot follow. */
public final class PlayerActivity extends LockedActivity implements Player.Listener {
    private static final String TAG = "PortolanPlayer";
    private static final int[] HEIGHTS = {0, 1080, 720, 480, 360}; // 0: the file as it is
    private static boolean warned;

    private final Handler clock = new Handler(Looper.getMainLooper());
    private final Runnable remember = this::remember;
    private Server server;
    private History history;
    private ExoPlayer player;
    private PlayerView view;
    private TextView title, quality;
    private LinearLayout top;
    private ViewGroup line; // the buttons beside the time, ours and those of the player
    private List<ImageButton> forFilms = List.of();
    private ImageButton mute;
    private boolean wide; // the picture fills the screen, its edges cut
    private ListenableFuture<MediaController> service;
    private RemoteFile file;
    private int height;
    private String conversion; // on the server, null when playing the file itself
    private List<MediaItem.SubtitleConfiguration> subtitles = List.of();

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        history = new History(this);
        PlaybackService.screens++;
        player = PlaybackService.player(this);
        player.addListener(this);

        view = new PlayerView(this);
        view.setBackgroundColor(Color.BLACK);
        view.setShowSubtitleButton(true);
        view.setShowNextButton(false);
        view.setShowPreviousButton(false);
        view.setShowBuffering(PlayerView.SHOW_BUFFERING_ALWAYS);
        view.setKeepScreenOn(true);
        FrameLayout root = new FrameLayout(this);
        root.setBackgroundColor(Color.BLACK);
        root.addView(view);
        controls(root);
        setContentView(root);
        WindowManager.LayoutParams window = getWindow().getAttributes();
        window.layoutInDisplayCutoutMode = WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_SHORT_EDGES;
        getWindow().setAttributes(window);
        getWindow().setBackgroundDrawable(new ColorDrawable(Color.BLACK));
        // Only to start the service and keep it while this screen lives: the player itself is shared.
        service = new MediaController.Builder(this, new SessionToken(this, new ComponentName(this, PlaybackService.class))).buildAsync();
    }

    /** All inside the player's own controls, so that everything comes and goes together: the name above, the buttons on the line of the time. */
    private void controls(FrameLayout root) {
        PlayerControlView controls = view.findViewById(androidx.media3.ui.R.id.exo_controller);
        // Its own way is in two times, the buttons first and the line of the film later. Here one fade for all.
        view.setControllerAnimationEnabled(false);
        LayoutTransition fade = new LayoutTransition();
        fade.disableTransitionType(LayoutTransition.CHANGE_APPEARING);
        fade.disableTransitionType(LayoutTransition.CHANGE_DISAPPEARING);
        fade.setStartDelay(LayoutTransition.APPEARING, 0);
        fade.setDuration(200);
        fade.addTransitionListener(new LayoutTransition.TransitionListener() {
            @Override
            public void startTransition(LayoutTransition transition, ViewGroup container, View one, int type) {
            }

            @Override
            public void endTransition(LayoutTransition transition, ViewGroup container, View one, int type) {
                // Screen readers looked when it was still transparent, and nothing else tells them to look again.
                container.notifySubtreeAccessibilityStateChanged(one, one, AccessibilityEvent.CONTENT_CHANGE_TYPE_SUBTREE);
            }
        });
        view.setLayoutTransition(fade);

        top = Ui.line(this);
        top.setBackground(new GradientDrawable(GradientDrawable.Orientation.TOP_BOTTOM, new int[]{0xAA000000, 0}));
        top.addView(white(R.drawable.back, R.string.go_back, view -> finish()));
        title = Ui.text(this, "", 16, R.attr.look_text, 600);
        title.setTextColor(Color.WHITE);
        title.setSingleLine();
        title.setEllipsize(TextUtils.TruncateAt.MIDDLE);
        title.setPadding(0, 0, Ui.dp(this, 10), 0);
        top.addView(title, new LinearLayout.LayoutParams(0, -2, 1));
        top.addView(white(R.drawable.cast, R.string.cast, button -> cast()));
        quality = Ui.text(this, "", 14.5f, R.attr.look_text, 700);
        quality.setTextColor(Color.WHITE);
        quality.setGravity(Gravity.CENTER);
        quality.setMinHeight(Ui.dp(this, 36));
        quality.setPadding(Ui.dp(this, 14), 0, Ui.dp(this, 14), 0);
        quality.setBackground(Ui.rounded(this, 0x40FFFFFF, Ui.dp(this, 10)));
        quality.setAccessibilityDelegate(Ui.asButton);
        quality.setOnClickListener(button -> chooseQuality());
        top.addView(quality);
        controls.addView(top, new FrameLayout.LayoutParams(-1, -2, Gravity.TOP));

        ImageButton fit = white(R.drawable.fit, R.string.fill_screen, null);
        fit.setOnClickListener(button -> {
            wide = !wide;
            view.setResizeMode(wide ? AspectRatioFrameLayout.RESIZE_MODE_ZOOM : AspectRatioFrameLayout.RESIZE_MODE_FIT);
            fit.setContentDescription(getString(wide ? R.string.fit_screen : R.string.fill_screen));
            view.showController(); // for a few seconds more
        });
        mute = white(R.drawable.sound_on, R.string.mute, button -> {
            player.setVolume(player.getVolume() > 0 ? 0 : 1);
            showVolume();
            view.showController();
        });
        forFilms = List.of(white(R.drawable.small_window, R.string.small_window, button -> small()), fit,
                white(R.drawable.rotate, R.string.rotate, button -> setRequestedOrientation(
                        getResources().getConfiguration().orientation == Configuration.ORIENTATION_LANDSCAPE
                                ? ActivityInfo.SCREEN_ORIENTATION_SENSOR_PORTRAIT : ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE)));
        line = view.findViewById(androidx.media3.ui.R.id.exo_basic_controls);
        line.addView(forFilms.get(0), 0);
        line.addView(fit, 1);
        line.addView(mute, 2);
        line.addView(forFilms.get(2), 3);
        fitLine();

        getWindow().setDecorFitsSystemWindows(false); // as recent versions of Android do for every app
        root.setOnApplyWindowInsetsListener((all, insets) -> {
            Insets bars = insets.getInsets(WindowInsets.Type.systemBars()), hole = insets.getInsets(WindowInsets.Type.displayCutout());
            int left = 0, right = 0;

            // The camera only pushes the name aside when it is really up there: held sideways, it is halfway down.
            if (insets.getDisplayCutout() != null) {
                for (Rect one : insets.getDisplayCutout().getBoundingRects()) {
                    if (one.top < Ui.dp(this, 64) && hole.top == 0) {
                        left = one.left <= 0 ? hole.left : left;
                        right = one.left > 0 ? hole.right : right;
                    }
                }
            }
            controls.setPadding(bars.left, 0, bars.right, bars.bottom);
            // The arrow is drawn in the middle of its button: moved so that it stands above the time.
            top.setPadding(Math.max(0, left - bars.left), Ui.dp(this, 6) + Math.max(bars.top, hole.top), Ui.dp(this, 14) + Math.max(0, right - bars.right), Ui.dp(this, 20));
            top.getChildAt(0).setTranslationX(-Ui.dp(this, 11));

            return insets;
        });
    }

    /** To a television of the house, which goes on from here. */
    private void cast() {
        if (file.away()) { // the TV asks our server, which does not have it
            Sheet.say(this, getString(R.string.cast), getString(R.string.cast_copy_first));

            return;
        }
        if (file == null) {
            return;
        }

        if (server.local().isEmpty() || server.far()) { // it fetches the film by itself, and has no VPN
            Sheet.say(this, getString(R.string.cast), getString(R.string.cast_at_home));

            return;
        }
        new CastPicker(this, (device, host, port) -> {
            JSONObject request = file.json();
            JSONArray items = new JSONArray(), names = new JSONArray();

            try {
                for (MediaItem.SubtitleConfiguration one : subtitles) {
                    items.put(new JSONObject().put("dir", file.dir()).put("name", RemoteFile.of(one.uri).name()));
                    names.put(one.label);
                }
                request.put("height", height).put("audio", conversion == null ? audioTrack() : 0).put("items", items);
            } catch (JSONException e) {
                throw new IllegalStateException(e);
            }
            Toast.makeText(this, getString(R.string.cast_joining, device), Toast.LENGTH_LONG).show();
            player.pause();
            server.<JSONObject>call("cast", request, ticket -> {
                CastService.start(this, file, device, host, port, ticket, names, player.getCurrentPosition() / 1000.0);
                startActivity(new Intent(this, CastActivity.class));
                finish();
            }, error -> Sheet.say(this, getString(R.string.cast), error));
        }).show();
    }

    /** Room for all of them beside the time, even on a narrow phone held upright. */
    private void fitLine() {
        int width = Ui.dp(this, getResources().getConfiguration().screenWidthDp < 480 ? 36 : 48);

        for (int i = 0; i < line.getChildCount(); i++) {
            View one = line.getChildAt(i);
            ViewGroup.MarginLayoutParams size = (ViewGroup.MarginLayoutParams) one.getLayoutParams();
            size.width = width;
            size.height = Ui.dp(this, 48);
            size.setMargins(0, 0, 0, 0);
            one.setLayoutParams(size);
            int across = (width - Ui.dp(this, 24)) / 2;
            one.setPadding(across, Ui.dp(this, 12), across, Ui.dp(this, 12));
        }
    }

    @Override
    public void onConfigurationChanged(Configuration changed) {
        super.onConfigurationChanged(changed);
        fitLine();
    }

    private ImageButton white(int icon, int label, View.OnClickListener action) {
        ImageButton button = Ui.button(this, icon, label, action);
        button.setImageTintList(ColorStateList.valueOf(Color.WHITE));

        return button;
    }

    private void showVolume() {
        boolean on = player.getVolume() > 0;
        mute.setImageResource(on ? R.drawable.sound_on : R.drawable.sound_off);
        mute.setContentDescription(getString(on ? R.string.mute : R.string.unmute));
    }

    /** What is playing, once it is known. */
    private void name() {
        boolean film = file.kind() == RemoteFile.Kind.VIDEO;
        title.setText(file.name());

        for (ImageButton one : forFilms) {
            one.setVisibility(film ? View.VISIBLE : View.GONE);
        }
        showVolume();
    }

    /** Android refuses windows that are too long or too tall. */
    static Rational ratio(int width, int height) {
        float ratio = Math.max(0.42f, Math.min(2.39f, (float) width / height));

        return new Rational(Math.round(ratio * 1000), 1000);
    }

    /** The film goes on in a corner of the screen, above the other apps, with Android's own pause button. */
    private void small() {
        PictureInPictureParams.Builder params = new PictureInPictureParams.Builder();
        VideoSize size = player.getVideoSize();

        if (size.width > 0 && size.height > 0) {
            params.setAspectRatio(ratio(Math.round(size.width * size.pixelWidthHeightRatio), size.height));
        }

        try {
            enterPictureInPictureMode(params.build());
        } catch (IllegalStateException e) { // not on this phone, or forbidden in the settings of Android
            Toast.makeText(this, R.string.no_small, Toast.LENGTH_LONG).show();
        }
    }

    @Override
    public void onPictureInPictureModeChanged(boolean small, Configuration configuration) {
        super.onPictureInPictureModeChanged(small, configuration);
        view.setUseController(!small);

        if (!small) {
            view.showController();
        }
    }

    @Override
    void unlocked() {
        view.setPlayer(player);
        MediaItem playing = player.getCurrentMediaItem();

        if (getIntent().getBooleanExtra("current", false)) { // from the notification
            if (playing == null) {
                finish();

                return;
            }
            file = RemoteFile.of(Uri.parse(playing.mediaId));
            server = Server.of(this, file.server());
            name();
            quality.setText(R.string.original);

            return;
        }
        file = RemoteFile.from(getIntent());
        server = Server.of(this, file.server());
        player.setVolume(1);
        name();

        if (file.kind() == RemoteFile.Kind.VIDEO) {
            WindowInsetsController system = getWindow().getInsetsController();
            system.setSystemBarsBehavior(WindowInsetsController.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE);
            system.hide(WindowInsets.Type.systemBars());
        }
        quality.setText(R.string.original);

        if (playing != null && playing.mediaId.equals(file.uri().toString()) && player.isPlaying()) {
            return;
        }
        player.stop();

        if (file.kind() == RemoteFile.Kind.VIDEO && server.far() && !warned) {
            new Sheet(this).head(R.string.public_route).text(getString(R.string.public_route_video))
                    .buttons(R.string.go_on, () -> {
                        warned = true;
                        findSubtitles();
                    }, R.string.cancel).whenCancelled(this::finish).show();
        } else {
            findSubtitles();
        }
    }

    /** "film.srt" or "film.fr.vtt" next to "film.mkv", then plays. */
    private void findSubtitles() {
        if (file.kind() != RemoteFile.Kind.VIDEO) {
            play(saved());

            return;
        }
        String base = file.name().substring(0, file.name().length() - file.extension().length() - 1);
        JSONObject request;

        try {
            request = new JSONObject().put("root", file.root()).put("dir", file.dir()).put("query", base);
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
        server.<JSONObject>call("search", request, page -> {
            List<MediaItem.SubtitleConfiguration> found = new ArrayList<>();
            JSONArray entries = page.optJSONArray("entries");

            for (int i = 0; i < entries.length(); i++) {
                JSONObject entry = entries.optJSONObject(i);
                String name = entry.optString("name");

                if (!name.startsWith(base) || !entry.optString("dir").equals(file.dir())) {
                    continue;
                }
                RemoteFile text = file.sibling(name);
                String type = switch (text.extension()) {
                    case "srt" -> MimeTypes.APPLICATION_SUBRIP;
                    case "vtt" -> MimeTypes.TEXT_VTT;
                    default -> null;
                };

                if (type == null) {
                    continue;
                }
                String between = name.substring(base.length(), name.length() - 4).replace(".", "");
                found.add(new MediaItem.SubtitleConfiguration.Builder(text.uri()).setMimeType(type)
                        .setSelectionFlags(found.isEmpty() ? C.SELECTION_FLAG_DEFAULT : 0) // put there to be read
                        .setLanguage(between.isEmpty() ? null : between).setLabel(between.isEmpty() ? name : between).build());
            }
            subtitles = found;
            play(saved());
        }, error -> play(saved()));
    }

    private long saved() {
        return history.position(file);
    }

    private void play(long from) {
        if (isDestroyed()) {
            return;
        }
        start(file.uri(), null, from);
    }

    private void start(Uri uri, String type, long from) {
        player.setMediaItem(new MediaItem.Builder().setUri(uri).setMimeType(type).setMediaId(file.uri().toString())
                .setSubtitleConfigurations(subtitles)
                .setMediaMetadata(new MediaMetadata.Builder().setTitle(file.name()).build()).build(), from);
        player.prepare();
        player.play();
        clock.removeCallbacks(remember);
        clock.postDelayed(remember, 5000);
    }

    private void convert(int wanted) {
        long from = player.getCurrentPosition();
        player.stop();
        stopConversion();
        height = wanted;
        quality.setText(wanted == 0 ? getString(R.string.original) : wanted + "p");

        if (wanted == 0) {
            play(from);

            return;
        }
        JSONObject request = file.json();

        try {
            request.put("height", wanted).put("audio", audioTrack());
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
        server.<JSONObject>call("convert", request, answer -> {
            if (isDestroyed()) {
                return;
            }
            conversion = answer.optString("id");
            start(PieceSource.playlist(server, answer), MimeTypes.APPLICATION_M3U8, from);
        }, this::fail);
    }

    /** Which sound was playing, for the converted film to keep it. */
    private int audioTrack() {
        int i = 0;

        for (Tracks.Group group : player.getCurrentTracks().getGroups()) {
            if (group.getType() != C.TRACK_TYPE_AUDIO) {
                continue;
            }

            if (group.isSelected()) {
                return i;
            }
            i++;
        }

        return 0;
    }

    private void stopConversion() {
        if (conversion == null) {
            return;
        }
        JSONObject request = new JSONObject();

        try {
            request.put("convert", conversion);
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
        server.call("stop", request, done -> { }, error -> { });
        conversion = null;
    }

    private void chooseQuality() {
        if (file == null) {
            return;
        }
        Sheet sheet = new Sheet(this).head(R.string.quality);

        for (int one : HEIGHTS) {
            sheet.choice(R.drawable.video, one == 0 ? getString(R.string.original) : one + "p", "", one == height, () -> {
                if (one != height) {
                    convert(one);
                }
            });
        }
        sheet.show();
    }

    // What the player says

    @Override
    public void onTracksChanged(Tracks tracks) {
        if (conversion != null || height != 0 || file == null || tracks.isEmpty()) {
            return;
        }
        boolean unreadable = tracks.containsType(C.TRACK_TYPE_VIDEO) && !tracks.isTypeSupported(C.TRACK_TYPE_VIDEO, true)
                || tracks.containsType(C.TRACK_TYPE_AUDIO) && !tracks.isTypeSupported(C.TRACK_TYPE_AUDIO, true);

        if (unreadable) {
            convertInstead();
        }
    }

    @Override
    public void onPlayerError(PlaybackException error) {
        Log.w(TAG, "playback", error);
        boolean network = error.errorCode >= PlaybackException.ERROR_CODE_IO_UNSPECIFIED && error.errorCode < 3000;

        if (!network && height == 0) {
            convertInstead();

            return;
        }

        for (Throwable cause = error; cause != null; cause = cause.getCause()) {
            if (cause instanceof Server.Refusal) {
                fail(cause.getMessage());

                return;
            }

            if (cause instanceof IOException && cause.getCause() == null) {
                break;
            }
        }
        fail(getString(network ? R.string.unreachable : R.string.not_readable));
    }

    private void convertInstead() {
        Log.i(TAG, "converting");
        Toast.makeText(this, R.string.converting, Toast.LENGTH_LONG).show();
        clock.post(() -> convert(1080)); // not from inside the player's own call
    }

    private void fail(String message) {
        if (isFinishing()) {
            return;
        }
        long from = player.getCurrentPosition();
        new Sheet(this).head(R.string.not_played).text(message).buttons(R.string.try_again, () -> {
            if (player.getCurrentMediaItem() == null) {
                play(from);
            } else {
                player.prepare();
                player.play();
            }
        }, R.string.close).whenCancelled(this::finish).show();
    }

    // Where one stopped

    private void remember() {
        clock.removeCallbacks(remember);

        if (file == null || player.getDuration() <= 0) {
            clock.postDelayed(remember, 5000);

            return;
        }
        long at = player.getCurrentPosition(), length = player.getDuration();
        // Short files, and the last moments, start over.
        boolean whole = length < 5 * 60_000 || at < 30_000 || at > length - length / 20;
        history.put(file, whole ? 0 : at, length);
        clock.postDelayed(remember, 5000);
    }

    @Override
    protected void onStop() {
        super.onStop();
        remember();
        clock.removeCallbacks(remember);

        if (file != null && file.kind() == RemoteFile.Kind.VIDEO) {
            player.pause();
        }
    }

    @Override
    protected void onRestart() {
        super.onRestart();
        clock.postDelayed(remember, 5000);
    }

    @Override
    protected void onDestroy() {
        clock.removeCallbacksAndMessages(null);
        player.removeListener(this);
        view.setPlayer(null);
        boolean music = file != null && file.kind() == RemoteFile.Kind.AUDIO && conversion == null && player.isPlaying();

        if (!music && isFinishing()) {
            player.stop();
            player.clearMediaItems();
            stopConversion();
        }
        PlaybackService.screens--;
        MediaController.releaseFuture(service);
        super.onDestroy();
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        setIntent(intent);
    }
}
