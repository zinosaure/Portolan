package io.github.zinosaure.portolan;

import android.content.res.ColorStateList;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.text.format.DateUtils;
import android.view.Gravity;
import android.widget.ImageButton;
import android.widget.LinearLayout;
import android.widget.SeekBar;
import android.widget.TextView;

/** The remote control of what a television plays. */
public final class CastActivity extends BaseActivity {
    private final Handler clock = new Handler(Looper.getMainLooper());
    private final Runnable tick = this::tick;
    private TextView title, place, at, length;
    private ImageButton toggle;
    private SeekBar film, volume;
    private Boolean shown; // whether the button says that it plays
    private boolean moving; // a finger is on one of the bars

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        LinearLayout root = Ui.column(this);
        root.setFitsSystemWindows(true);
        root.addView(new Ui.Header(this, getString(R.string.cast)));
        LinearLayout middle = Ui.column(this);
        middle.setGravity(Gravity.CENTER);
        middle.setPadding(Ui.dp(this, 24), 0, Ui.dp(this, 24), Ui.dp(this, 24));
        middle.addView(Ui.icon(this, R.drawable.cast, R.attr.look_accent, 72), new LinearLayout.LayoutParams(Ui.dp(this, 72), Ui.dp(this, 72)));
        title = Ui.title(this, "", 20);
        title.setGravity(Gravity.CENTER);
        middle.addView(title, Ui.wide(this, 22));
        place = Ui.text(this, "", 15, R.attr.look_muted, 500);
        place.setGravity(Gravity.CENTER);
        middle.addView(place, Ui.wide(this, 6));

        film = bar(R.string.position, to -> CastService.running().seek(to));
        middle.addView(film, Ui.wide(this, 30));
        LinearLayout times = Ui.line(this);
        at = Ui.text(this, "", 14, R.attr.look_muted, 600);
        length = Ui.text(this, "", 14, R.attr.look_muted, 600);
        times.addView(at, new LinearLayout.LayoutParams(0, -2, 1));
        times.addView(length);
        times.setPadding(Ui.dp(this, 14), 0, Ui.dp(this, 14), 0);
        middle.addView(times, Ui.wide(this, 2));

        LinearLayout buttons = Ui.line(this);
        buttons.setGravity(Gravity.CENTER);
        buttons.addView(jump(R.string.back_ten, "-10", -10));
        toggle = Ui.button(this, R.drawable.pause, R.string.pause, view -> {
            if (CastService.running() != null) {
                CastService.running().toggle();
            }
        });
        toggle.setImageTintList(ColorStateList.valueOf(Look.color(this, R.attr.look_on_accent)));
        toggle.setBackground(Ui.rounded(this, Look.color(this, R.attr.look_accent), Ui.dp(this, 36)));
        LinearLayout.LayoutParams large = new LinearLayout.LayoutParams(Ui.dp(this, 72), Ui.dp(this, 72));
        large.setMargins(Ui.dp(this, 22), 0, Ui.dp(this, 22), 0);
        toggle.setPadding(Ui.dp(this, 20), Ui.dp(this, 20), Ui.dp(this, 20), Ui.dp(this, 20));
        buttons.addView(toggle, large);
        buttons.addView(jump(R.string.forward_thirty, "+30", 30));
        middle.addView(buttons, Ui.wide(this, 22));

        LinearLayout loud = Ui.line(this);
        loud.addView(Ui.icon(this, R.drawable.sound_on, R.attr.look_muted, 24));
        volume = bar(R.string.volume, to -> CastService.running().volume(to / 100.0));
        volume.setMax(100);
        loud.addView(volume, new LinearLayout.LayoutParams(0, -2, 1));
        middle.addView(loud, Ui.wide(this, 26));
        middle.addView(Ui.secondary(this, R.string.cast_stop, () -> {
            if (CastService.running() != null) {
                CastService.running().stop();
            }
        }), Ui.wide(this, 18));
        root.addView(middle, new LinearLayout.LayoutParams(-1, 0, 1));
        setContentView(root);
    }

    private interface Moved {
        void to(int value);
    }

    private SeekBar bar(int label, Moved moved) {
        SeekBar bar = new SeekBar(this);
        bar.setContentDescription(getString(label));
        ColorStateList color = ColorStateList.valueOf(Look.color(this, R.attr.look_accent));
        bar.setProgressTintList(color);
        bar.setThumbTintList(color);
        bar.setMinimumHeight(Ui.dp(this, 48));
        bar.setOnSeekBarChangeListener(new SeekBar.OnSeekBarChangeListener() {
            @Override
            public void onProgressChanged(SeekBar one, int value, boolean byHand) {
                if (byHand && one == film) {
                    at.setText(DateUtils.formatElapsedTime(value));
                }
            }

            @Override
            public void onStartTrackingTouch(SeekBar one) {
                moving = true;
            }

            @Override
            public void onStopTrackingTouch(SeekBar one) {
                moving = false;

                if (CastService.running() != null) {
                    moved.to(one.getProgress());
                }
            }
        });

        return bar;
    }

    private TextView jump(int label, String shown, int by) {
        TextView button = Ui.text(this, shown, 17, R.attr.look_text, 700);
        button.setGravity(Gravity.CENTER);
        button.setContentDescription(getString(label));
        button.setMinWidth(Ui.dp(this, 64));
        button.setMinHeight(Ui.dp(this, 56));
        button.setBackground(Ui.rounded(this, Look.color(this, R.attr.look_raised), Ui.dp(this, 28)));
        button.setAccessibilityDelegate(Ui.asButton);
        button.setOnClickListener(view -> {
            CastService cast = CastService.running();

            if (cast != null) {
                cast.seek(cast.at() + by);
            }
        });

        return button;
    }

    @Override
    protected void onStart() {
        super.onStart();
        CastService.watch(this::show);
        tick();
    }

    @Override
    protected void onStop() {
        super.onStop();
        CastService.watch(null);
        clock.removeCallbacks(tick);
    }

    private void tick() {
        show();
        clock.removeCallbacks(tick);
        clock.postDelayed(tick, 1000);
    }

    private void show() {
        CastService cast = CastService.running();

        if (cast == null || cast.file() == null) { // over, here or there
            finish();

            return;
        }
        say(title, cast.file().stem());
        say(place, getString(cast.ready() ? R.string.cast_on : R.string.cast_joining, cast.device()));

        if (shown == null || shown != cast.playing()) {
            shown = cast.playing();
            toggle.setImageResource(shown ? R.drawable.pause : R.drawable.play);
            toggle.setContentDescription(getString(shown ? R.string.pause : R.string.resume));
        }
        toggle.setAlpha(cast.waiting() ? 0.5f : 1);

        if (moving) {
            return;
        }
        film.setMax((int) Math.max(1, cast.length()));
        film.setProgress((int) cast.at());
        say(at, DateUtils.formatElapsedTime((long) cast.at()));
        say(length, cast.length() > 0 ? DateUtils.formatElapsedTime((long) cast.length()) : "");
        volume.setProgress((int) Math.round(100 * cast.level()));
    }

    /** Only what changed: a screen reader would start over each time. */
    private static void say(TextView where, String what) {
        if (!what.contentEquals(where.getText())) {
            where.setText(what);
        }
    }
}
