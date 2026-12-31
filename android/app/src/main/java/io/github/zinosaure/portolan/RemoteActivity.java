package io.github.zinosaure.portolan;

import android.app.ActivityManager;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Context;
import android.content.Intent;
import android.graphics.Insets;
import android.net.Uri;
import android.os.Bundle;
import android.os.Handler;
import android.os.HandlerThread;
import android.os.Looper;
import android.util.Log;
import android.view.Gravity;
import android.view.SurfaceHolder;
import android.view.View;
import android.view.WindowInsets;
import android.view.WindowInsetsController;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.TextView;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.IOException;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;

/** One application of the server, which has the whole screen. Android keeps each among the recent apps, and can put two side by side. */
public final class RemoteActivity extends LockedActivity implements SurfaceHolder.Callback, RemoteView.Hands {
    private static final String TAG = "PortolanRemote";
    private static final int LARGEST = 2560;
    private static final double[] SIZES = {0.48, 0.62, 0.8}; // of the letters, against those of Android

    private final Handler ui = new Handler(Looper.getMainLooper());
    private final Runnable resized = this::resize, alive = this::alive;
    private Server server;
    private String app, name;
    private FrameLayout page;
    private RemoteView view;
    private KeyBar keys;
    private LinearLayout waiting;
    private HandlerThread mouth; // what is said goes from one thread, in order
    private Handler say;
    private AppStream stream;
    private Film film;
    private boolean ready, surface;
    private int width, height;

    /** By which Android knows the task of each. */
    private static Uri address(Server server, String app) {
        return new Uri.Builder().scheme("portolan").authority("app").appendPath(server.id).appendPath(app).build();
    }

    static void open(Context context, Server server, String app, String name, String kind) {
        context.startActivity(new Intent(context, RemoteActivity.class).setData(address(server, app))
                .putExtra("name", name).putExtra("kind", kind).addFlags(Intent.FLAG_ACTIVITY_NEW_DOCUMENT));
    }

    /** It was quit from another screen: its own goes too, or going back to it would begin it anew. */
    static void gone(Context context, Server server, String app) {
        for (ActivityManager.AppTask task : context.getSystemService(ActivityManager.class).getAppTasks()) {
            if (address(server, app).equals(task.getTaskInfo().baseIntent.getData())) {
                task.finishAndRemoveTask();
            }
        }
    }

    @Override
    Places part() {
        return Places.APPS;
    }

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        server = Server.of(this, getIntent().getData().getPathSegments().get(0));
        app = getIntent().getData().getPathSegments().get(1);
        view = new RemoteView(this);
        view.with(this);
        view.getHolder().addCallback(this);
        named();
        page = new FrameLayout(this) {
            /** The answer to the lock shows it. When one comes back, nothing else tells: see LockedActivity. */
            @Override
            public void onVisibilityAggregated(boolean visible) {
                super.onVisibilityAggregated(visible);

                if (visible && stream == null) {
                    connect();
                }
            }
        };
        page.setBackgroundColor(0xFF000000);
        page.addView(view);
        waiting = Ui.column(this);
        waiting.setGravity(Gravity.CENTER);
        waiting.setBackgroundColor(0xB3000000); // over the last picture, which may be white
        waiting.setClickable(true); // and nothing goes through to it
        page.addView(waiting);
        keys = new KeyBar(this);
        fillKeys();
        LinearLayout root = Ui.column(this);
        root.addView(page, new LinearLayout.LayoutParams(-1, 0, 1));
        root.addView(keys);
        getWindow().setDecorFitsSystemWindows(false);
        root.setOnApplyWindowInsetsListener((all, insets) -> {
            Insets edges = insets.getInsets(WindowInsets.Type.displayCutout() | WindowInsets.Type.ime()), bars = insets.getInsets(WindowInsets.Type.systemBars());
            root.setPadding(Math.max(edges.left, bars.left), Math.max(edges.top, bars.top), Math.max(edges.right, bars.right), Math.max(edges.bottom, bars.bottom));

            return WindowInsets.CONSUMED;
        });
        setContentView(root);
        WindowInsetsController system = getWindow().getInsetsController();

        if (system != null) {
            system.setSystemBarsBehavior(WindowInsetsController.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE);
            system.hide(WindowInsets.Type.statusBars());
        }
        page.addOnLayoutChangeListener((one, left, top, right, bottom, a, b, c, d) -> {
            if (right - left != c - a || bottom - top != d - b) {
                ui.removeCallbacks(resized);
                ui.postDelayed(resized, 250); // the keyboard comes in little by little
            }
        });
        say(getString(R.string.app_opening, name), true);
    }

    /** After a restart of the phone, Android has kept the address of an application and nothing else: the server then tells what it is. */
    private void named() {
        name = getIntent().getStringExtra("name");

        if (name == null) {
            name = getString(R.string.app_unnamed);
        } else {
            setTaskDescription(new ActivityManager.TaskDescription(name));
        }
        view.setContentDescription(name);
    }

    private void learn(JSONArray apps) {
        for (int i = 0; apps != null && i < apps.length(); i++) {
            JSONObject one = apps.optJSONObject(i);

            if (app.equals(one.optString("id"))) {
                getIntent().putExtra("name", one.optString("name")).putExtra("kind", one.optString("kind"));
                named();
                say(getString(R.string.app_opening, name), true);
            }
        }
    }

    private void say(String text, boolean busy) {
        waiting.removeAllViews();

        if (busy) {
            waiting.addView(new ProgressBar(this));
        }
        TextView line = Ui.text(this, text, 16, R.attr.look_text, 500);
        line.setTextColor(0xFFFFFFFF);
        line.setGravity(Gravity.CENTER);
        line.setPadding(Ui.dp(this, 30), Ui.dp(this, 16), Ui.dp(this, 30), Ui.dp(this, 16));
        waiting.addView(line);

        if (!busy) {
            LinearLayout.LayoutParams small = new LinearLayout.LayoutParams(Ui.dp(this, 220), -2);
            waiting.addView(Ui.primary(this, R.string.app_again, this::connect), small);
            waiting.addView(Ui.secondary(this, R.string.close, this::over), new LinearLayout.LayoutParams(small));
        }
        waiting.setVisibility(View.VISIBLE);
    }

    private void fillKeys() {
        keys.clear();
        keys.key("⋮", R.string.menu, false, this::menu);
        keys.key("⌨", R.string.app_keyboard, false, view::showKeyboard);
        keys.fill(view);
    }

    @Override
    public void changed() {
        fillKeys();
    }

    // Coming and going

    @Override
    void unlocked() {
        ready = true;
        connect();
    }

    @Override
    protected void onStart() {
        super.onStart();

        if (ready && stream == null) {
            connect();
        }
    }

    /** Out of sight nothing is sent any more. The application itself goes on. */
    @Override
    protected void onStop() {
        super.onStop();
        leave();
    }

    @Override
    public void surfaceCreated(SurfaceHolder holder) {
        surface = true;
        connect();
    }

    @Override
    public void surfaceChanged(SurfaceHolder holder, int format, int width, int height) {
    }

    @Override
    public void surfaceDestroyed(SurfaceHolder holder) {
        surface = false;
        leave();
    }

    private void leave() {
        ui.removeCallbacks(alive);

        if (stream != null) {
            stream.close();
            stream = null;
        }

        if (film != null) {
            film.close();
            film = null;
        }

        if (mouth != null) {
            mouth.quitSafely();
            mouth = null;
        }
    }

    /** What to ask for: the size of the page, within what the server films, in pairs. */
    private int[] room() {
        double less = Math.min(1, (double) LARGEST / Math.max(1, Math.max(page.getWidth(), page.getHeight())));

        return new int[]{(int) (page.getWidth() * less) & ~1, (int) (page.getHeight() * less) & ~1};
    }

    private double scale() {
        int size = getSharedPreferences("apps", MODE_PRIVATE).getInt("size", 1);

        return Math.round(getResources().getDisplayMetrics().density * SIZES[size] * 20) / 20.0;
    }

    /** The page is hidden until the lock is answered, and again after five minutes away: nothing is heard of the application before. */
    private boolean seen() {
        return ready && surface && page.isShown() && page.getWidth() > 0 && !isFinishing();
    }

    private void connect() {
        if (!seen()) {
            return;
        }
        leave();
        say(getString(R.string.app_opening, name), true);
        // Something is asked first: it says where the server is, and what time it is there.
        server.<JSONObject>call("apps", new JSONObject(), found -> {
            if (!seen() || stream != null) {
                return;
            }

            if (!getIntent().hasExtra("name")) {
                learn(found.optJSONArray("apps"));
            }
            int[] room = room(); // now: looking for the server may have taken long enough to turn the phone
            width = room[0];
            height = room[1];
            mouth = new HandlerThread("hands");
            mouth.start();
            say = new Handler(mouth.getLooper());
            film = new Film(view.getHolder().getSurface(), () -> ui.post(() -> {
                if (stream != null) {
                    leave();
                    say(getString(R.string.app_lost), false);
                }
            }));
            stream = new AppStream(server.door(), app, width, height, scale(), new Ears(film));
            ui.postDelayed(alive, 15_000);
        }, error -> say(error, false));
    }

    private void alive() {
        send(AppStream.STILL_HERE, new byte[0]);
        ui.postDelayed(alive, 15_000);
    }

    /** For one connection: what the one before still says is not listened to. */
    private final class Ears implements AppStream.Listener {
        private final Film mine;

        Ears(Film mine) {
            this.mine = mine;
        }

        private void show(Runnable news) {
            ui.post(() -> {
                if (film == mine) {
                    news.run();
                }
            });
        }

        private void stop(String why) {
            show(() -> {
                leave();
                say(why, false);
            });
        }

        @Override
        public void heard(byte[] message) {
            try {
                switch (message[0]) {
                    case AppStream.SIZE -> {
                        ByteBuffer size = ByteBuffer.wrap(message, 1, 4);
                        mine.size(size.getShort() & 0xffff, size.getShort() & 0xffff);
                        show(() -> {
                            waiting.setVisibility(View.GONE);
                            resize(); // the phone may have been turned while it opened
                        });
                    }
                    case AppStream.PICTURE -> {
                        send(AppStream.GOT, new byte[0]);
                        mine.picture(message);
                    }
                    case AppStream.SOUND_KIND -> mine.soundKind(message);
                    case AppStream.SOUND -> mine.sound(message);
                    case AppStream.TEXT -> copied(new String(message, 1, message.length - 1, StandardCharsets.UTF_8));
                    default -> { }
                }
            } catch (IOException | RuntimeException e) {
                Log.w(TAG, "not shown", e);

                if (message[0] == AppStream.SIZE) { // without its sound an application can still be used, not without its pictures
                    stop(getString(R.string.app_too_large));
                }
            }
        }

        @Override
        public void ended(String why) {
            if (why.equals("ended")) {
                show(RemoteActivity.this::over); // it was closed, as one closes a window
            } else {
                stop(why.isEmpty() ? getString(R.string.app_lost) : why.equals("failed") ? getString(R.string.app_failed) : why);
            }
        }
    }

    @Override
    public void send(int kind, byte[] body) {
        AppStream to = stream;
        Handler by = say;

        if (to != null && by != null) {
            by.post(() -> to.send(kind, body));
        }
    }

    private void resize() {
        int[] room = room();

        // While it opens nobody hears it: this is done again with the first picture.
        if (stream == null || waiting.getVisibility() == View.VISIBLE || room[0] < 200 || room[1] < 200 || room[0] == width && room[1] == height) {
            return;
        }
        width = room[0];
        height = room[1];
        send(AppStream.NEW_SIZE, ByteBuffer.allocate(4).putShort((short) width).putShort((short) height).array());
    }

    // The menu

    private void menu() {
        Sheet sheet = new Sheet(this).head(AppsActivity.icon(getIntent().getStringExtra("kind")), name, server.name());
        sheet.tile(R.drawable.paste, R.string.shell_paste, this::paste);
        sheet.tile(R.drawable.copy, R.string.copy, () -> send(AppStream.COPY, new byte[0]));
        sheet.tile(R.drawable.text_size, R.string.app_letters, this::letters);
        sheet.tile(R.drawable.apps, R.string.app_others, () -> Places.APPS.go(this));
        sheet.danger(R.drawable.close, R.string.app_quit, () -> Sheet.confirm(this, getString(R.string.app_quit), getString(R.string.app_quit_sure, name), R.string.app_quit_yes, this::quit));
        sheet.show();
    }

    private void paste() {
        ClipData clip = getSystemService(ClipboardManager.class).getPrimaryClip();

        if (clip != null && clip.getItemCount() > 0) {
            send(AppStream.PASTED, String.valueOf(clip.getItemAt(0).coerceToText(this)).getBytes(StandardCharsets.UTF_8));
        }
    }

    private void copied(String text) {
        ui.post(() -> {
            getSystemService(ClipboardManager.class).setPrimaryClip(ClipData.newPlainText("", text));
            Toast.makeText(this, R.string.copied, Toast.LENGTH_SHORT).show();
        });
    }

    private void letters() {
        int now = getSharedPreferences("apps", MODE_PRIVATE).getInt("size", 1);
        int[] names = {R.string.app_small, R.string.app_middle, R.string.app_large};
        Sheet sheet = new Sheet(this).head(R.drawable.text_size, getString(R.string.app_letters), getString(R.string.app_letters_about));

        for (int i = 0; i < names.length; i++) {
            int size = i;
            sheet.choice(R.drawable.text_size, getString(names[i]), "", i == now, () -> getSharedPreferences("apps", MODE_PRIVATE).edit().putInt("size", size).apply());
        }
        sheet.show();
    }

    /** The rest of the app is shown again, as it was. By itself, Android goes to the launcher when one came here by the list of those that are open. */
    private void over() {
        for (ActivityManager.AppTask task : getSystemService(ActivityManager.class).getAppTasks()) {
            if (!Places.beside(task.getTaskInfo().baseIntent)) {
                task.moveToFront();
                break;
            }
        }
        finishAndRemoveTask();
    }

    private void quit() {
        try {
            server.call("closeapp", new JSONObject().put("app", app), done -> over(), error -> Toast.makeText(this, error, Toast.LENGTH_LONG).show());
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
    }
}
