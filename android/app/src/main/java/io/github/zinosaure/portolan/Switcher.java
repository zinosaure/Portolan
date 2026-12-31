package io.github.zinosaure.portolan;

import android.annotation.SuppressLint;
import android.app.Activity;
import android.app.ActivityManager;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.res.ColorStateList;
import android.graphics.Insets;
import android.graphics.Rect;
import android.view.Gravity;
import android.view.HapticFeedbackConstants;
import android.view.MotionEvent;
import android.view.View;
import android.view.ViewConfiguration;
import android.view.WindowInsets;
import android.widget.FrameLayout;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import java.util.List;

/**
 * A small button over the screens, to go from any part of the app to another. It is put where one likes, along an edge, and is there on all of them;
 * it is hardly seen when it is not used. A tap opens the list beside it, with the applications of the server that are open.
 */
@SuppressLint("ViewConstructor")
final class Switcher extends FrameLayout {
    private static final int SIZE = 46, MARGIN = 8, REST = 2500;
    private static final float FAINT = 0.38f;

    private final Activity activity;
    private final Places here;
    private final ImageView button;
    private final View shade;
    private final SharedPreferences saved;
    private final SharedPreferences.OnSharedPreferenceChangeListener moved = (all, key) -> follow(); // a field, or Android would let go of it
    private final Runnable fade = this::fade;
    private View panel;
    private float fromX, fromY, startX, startY;
    private boolean moving;

    Switcher(Activity activity, Places here) {
        super(activity);
        this.activity = activity;
        this.here = here;
        saved = activity.getSharedPreferences("switcher", Activity.MODE_PRIVATE);
        saved.registerOnSharedPreferenceChangeListener(moved);
        shade = new View(activity);
        shade.setBackgroundColor(0x8C000000);
        shade.setVisibility(GONE);
        shade.setContentDescription(activity.getString(R.string.close));
        shade.setOnClickListener(view -> close());
        addView(shade, new LayoutParams(-1, -1));
        button = Ui.icon(activity, R.drawable.switcher, R.attr.look_text, SIZE);
        button.setScaleType(ImageView.ScaleType.CENTER);
        button.setBackground(Ui.filled(activity, R.attr.look_raised, dp(16)));
        button.setElevation(dp(3));
        button.setContentDescription(activity.getString(R.string.switcher));
        button.setAccessibilityDelegate(Ui.asButton);
        button.setImportantForAccessibility(IMPORTANT_FOR_ACCESSIBILITY_YES);
        button.setOnClickListener(view -> toggle());
        button.setOnTouchListener(this::touched);
        button.setAlpha(FAINT);
        addView(button, new LayoutParams(dp(SIZE), dp(SIZE)));
    }

    private int dp(float value) {
        return Ui.dp(getContext(), value);
    }

    /** Over all that this screen has. */
    static Switcher over(Activity activity, Places here) {
        Switcher one = new Switcher(activity, here);
        activity.addContentView(one, new LayoutParams(-1, -1));

        return one;
    }

    // Where it is

    private Rect room() {
        WindowInsets around = getRootWindowInsets();
        int[] at = new int[2];
        getLocationInWindow(at);
        Insets bars = around == null ? Insets.NONE : around.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout() | WindowInsets.Type.ime());
        View window = getRootView();
        int top = Math.max(0, bars.top - at[1]), bottom = Math.max(0, at[1] + getHeight() - (window.getHeight() - bars.bottom));
        int left = Math.max(0, bars.left - at[0]), right = Math.max(0, at[0] + getWidth() - (window.getWidth() - bars.right));

        return new Rect(left + dp(MARGIN), top + dp(MARGIN), getWidth() - right - dp(MARGIN + SIZE), getHeight() - bottom - dp(MARGIN + SIZE));
    }

    @Override
    protected void onLayout(boolean changed, int left, int top, int right, int bottom) {
        super.onLayout(changed, left, top, right, bottom);
        follow();
    }

    /** The keyboard covers some screens without changing their size. It is not settled here: this comes before the sizes are known. */
    @Override
    public WindowInsets onApplyWindowInsets(WindowInsets insets) {
        requestLayout();

        return super.onApplyWindowInsets(insets);
    }

    /** Where the last finger put it, on whichever screen. */
    private void follow() {
        if (!moving) {
            settle(false);
        }
    }

    /** Along the edge that was chosen, as high in this screen as in the others. On the left at first: the other side has the dots of the files. */
    private void settle(boolean slowly) {
        Rect room = room();
        float x = saved.getBoolean("left", true) ? room.left : room.right, y = room.top + saved.getFloat("height", 0.62f) * Math.max(0, room.height());

        if (slowly) {
            button.animate().x(x).y(y).setDuration(160);
        } else {
            button.setX(x);
            button.setY(y);
        }
        // The gesture "back" begins on the same edge: not where this is.
        button.setSystemGestureExclusionRects(List.of(new Rect(0, 0, dp(SIZE), dp(SIZE))));
    }

    private boolean touched(View view, MotionEvent event) {
        switch (event.getActionMasked()) {
            case MotionEvent.ACTION_DOWN -> {
                fromX = event.getRawX();
                fromY = event.getRawY();
                startX = button.getX();
                startY = button.getY();
                wake();
            }
            case MotionEvent.ACTION_MOVE -> {
                float overX = event.getRawX() - fromX, overY = event.getRawY() - fromY;

                if (!moving && panel == null && Math.hypot(overX, overY) > ViewConfiguration.get(activity).getScaledTouchSlop()) {
                    moving = true;
                    button.performHapticFeedback(HapticFeedbackConstants.CLOCK_TICK);
                }

                if (moving) {
                    Rect room = room();
                    button.setX(Math.max(room.left, Math.min(room.right, startX + overX)));
                    button.setY(Math.max(room.top, Math.min(room.bottom, startY + overY)));
                }
            }
            case MotionEvent.ACTION_UP -> {
                if (!moving) {
                    button.performClick();

                    return true;
                }
                Rect room = room();
                saved.edit().putBoolean("left", button.getX() < (room.left + room.right) / 2f)
                        .putFloat("height", room.height() <= 0 ? 0.62f : (button.getY() - room.top) / room.height()).apply();
                moving = false;
                settle(true);
                rest();
            }
            case MotionEvent.ACTION_CANCEL -> {
                moving = false;
                settle(true);
                rest();
            }
            default -> {
            }
        }

        return true;
    }

    // How it looks

    private void wake() {
        removeCallbacks(fade);
        button.animate().alpha(1).setDuration(90);
    }

    private void rest() {
        removeCallbacks(fade);
        postDelayed(fade, REST);
    }

    private void fade() {
        if (panel == null) {
            button.animate().alpha(FAINT).setDuration(400);
        }
    }

    // The list

    private void toggle() {
        if (panel == null) {
            open();
        } else {
            close();
        }
    }

    boolean opened() {
        return panel != null;
    }

    boolean close() {
        if (panel == null) {
            return false;
        }
        removeView(panel);
        panel = null;
        shade.setVisibility(GONE);
        rest();

        return true;
    }

    private void open() {
        wake();
        LinearLayout list = Ui.column(activity);
        list.setPadding(dp(8), dp(8), dp(8), dp(8));

        for (Places one : Places.values()) {
            boolean on = one == here && !(activity instanceof RemoteActivity); // an application is not the list of them
            entry(list, one.icon, activity.getString(one.label), on, () -> one.go(activity));
        }
        boolean first = true;

        for (ActivityManager.AppTask task : activity.getSystemService(ActivityManager.class).getAppTasks()) {
            Intent begun = task.getTaskInfo().baseIntent;
            String name = begun.getStringExtra("name");

            if (begun.getComponent() == null || !begun.getComponent().getClassName().equals(RemoteActivity.class.getName()) || name == null) {
                continue;
            }

            if (first) {
                TextView title = Ui.text(activity, activity.getString(R.string.switcher_open), 12.5f, R.attr.look_muted, 600);
                title.setPadding(dp(12), dp(10), dp(12), dp(4));
                title.setAccessibilityHeading(true);
                list.addView(title);
                first = false;
            }
            boolean shown = task.getTaskInfo().taskId == activity.getTaskId();
            entry(list, AppsActivity.icon(begun.getStringExtra("kind")), name, shown, task::moveToFront);
        }
        ScrollView scroll = new ScrollView(activity);
        scroll.setVerticalScrollBarEnabled(false);
        scroll.setBackground(Ui.filled(activity, R.attr.look_surface, dp(24)));
        scroll.setElevation(dp(6));
        scroll.addView(list);
        Rect room = room();
        boolean left = button.getX() < getWidth() / 2f;
        int wide = dp(212), above = (int) button.getY() - room.top, below = room.bottom - (int) button.getY();
        scroll.measure(MeasureSpec.makeMeasureSpec(wide, MeasureSpec.EXACTLY), MeasureSpec.makeMeasureSpec(0, MeasureSpec.UNSPECIFIED));
        int most = Math.max(above, below) - dp(8), high = Math.min(scroll.getMeasuredHeight(), most);
        boolean over = below < above;

        if (scroll.getMeasuredHeight() > most) { // more room beside it than above or below
            high = Math.min(scroll.getMeasuredHeight(), room.height() + dp(SIZE));
        }
        LayoutParams place = new LayoutParams(wide, high, Gravity.TOP | Gravity.START);
        place.leftMargin = left ? room.left : room.right + dp(SIZE) - wide;
        place.topMargin = over ? (int) button.getY() - dp(8) - high : (int) button.getY() + dp(SIZE + 8);

        if (scroll.getMeasuredHeight() > most) {
            place.leftMargin = left ? room.left + dp(SIZE + 8) : room.right - dp(8) - wide;
            place.topMargin = Math.max(room.top, Math.min((int) button.getY(), room.bottom + dp(SIZE) - high));
        }
        panel = scroll;
        shade.setVisibility(VISIBLE);
        addView(scroll, place);
        button.bringToFront();
    }

    private void entry(LinearLayout list, int icon, String name, boolean on, Runnable action) {
        Ui.Row row = new Ui.Row(activity).fill(icon, name, "");
        row.setMinimumHeight(dp(48));
        row.setPadding(dp(12), dp(4), dp(10), dp(4));
        int color = Look.color(activity, on ? R.attr.look_on_accent : R.attr.look_text);
        row.icon.setImageTintList(ColorStateList.valueOf(color));
        row.title.setTextColor(color);
        row.tap(() -> {
            close();

            if (!on) {
                action.run();
            }
        });

        if (on) {
            row.setBackground(Ui.filled(activity, R.attr.look_accent, dp(18)));
        }
        row.setSelected(on);
        list.addView(row);
    }
}
