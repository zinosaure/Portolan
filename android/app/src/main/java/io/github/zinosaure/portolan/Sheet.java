package io.github.zinosaure.portolan;

import android.app.Activity;
import android.app.Dialog;
import android.content.Context;
import android.content.res.ColorStateList;
import android.graphics.Color;
import android.graphics.drawable.GradientDrawable;
import android.text.InputType;
import android.text.Layout;
import android.text.TextUtils;
import android.view.Gravity;
import android.view.MotionEvent;
import android.view.VelocityTracker;
import android.view.View;
import android.view.ViewConfiguration;
import android.view.Window;
import android.view.WindowInsets;
import android.view.WindowInsetsController;
import android.view.WindowManager;
import android.view.inputmethod.EditorInfo;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import java.util.function.Consumer;

/**
 * A panel that rises from the bottom: every menu, question and list of the app. It draws everything itself,
 * since each maker arranges Android's own menus and dialogs its own way. Swipe it down to close it.
 */
final class Sheet extends Dialog {
    private static final int COLUMNS = 4;

    private final Activity activity;
    private final LinearLayout body;
    private final Panel panel;
    private View scroller;
    private LinearLayout into; // the body, or the card being filled
    private LinearLayout tiles; // the row being filled
    private int filled = COLUMNS;
    private Runnable back;
    private EditText typing;

    Sheet(Activity activity) {
        super(activity);
        this.activity = activity;
        requestWindowFeature(Window.FEATURE_NO_TITLE);
        panel = new Panel(activity);
        View handle = new View(activity);
        handle.setBackground(Ui.rounded(activity, Look.color(activity, R.attr.look_line), dp(2)));
        LinearLayout.LayoutParams small = new LinearLayout.LayoutParams(dp(36), dp(4));
        small.gravity = Gravity.CENTER_HORIZONTAL;
        small.topMargin = dp(10);
        small.bottomMargin = dp(6);
        panel.addView(handle, small);
        body = Ui.column(activity);
        body.setPadding(dp(16), 0, dp(16), dp(12));
        into = body;
        ScrollView scroll = new ScrollView(activity);
        scroll.setOverScrollMode(View.OVER_SCROLL_NEVER);
        scroll.addView(body);
        scroller = scroll;
        panel.addView(scroll, new LinearLayout.LayoutParams(-1, -2, 1));

        FrameLayout around = new FrameLayout(activity);
        int width = activity.getResources().getDisplayMetrics().widthPixels;
        around.addView(panel, new FrameLayout.LayoutParams(Math.min(width, dp(560)), -2, Gravity.BOTTOM | Gravity.CENTER_HORIZONTAL));
        around.setOnClickListener(view -> cancel());
        around.setSoundEffectsEnabled(false);
        around.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        around.setOnApplyWindowInsetsListener((view, insets) -> {
            around.setPadding(0, insets.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout()).top + dp(24), 0, 0);
            panel.setPadding(0, 0, 0, insets.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.ime()).bottom + dp(4));

            return WindowInsets.CONSUMED;
        });
        setContentView(around);
        Window window = getWindow();
        window.setBackgroundDrawableResource(android.R.color.transparent);
        window.setDecorFitsSystemWindows(false);
        window.setNavigationBarContrastEnforced(false);
        window.addFlags(WindowManager.LayoutParams.FLAG_DRAWS_SYSTEM_BAR_BACKGROUNDS); // or Android paints them black
        window.setNavigationBarColor(Color.TRANSPARENT); // the panel goes on underneath
        window.setStatusBarColor(Color.TRANSPARENT);
        int light = WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS;
        window.getDecorView().post(() -> {
            WindowInsetsController bars = window.getInsetsController();

            if (bars != null) {
                bars.setSystemBarsAppearance(activity.getResources().getBoolean(R.bool.light) ? light : 0, light);
            }
        });
        WindowManager.LayoutParams attributes = window.getAttributes();
        attributes.width = attributes.height = WindowManager.LayoutParams.MATCH_PARENT;
        attributes.setFitInsetsTypes(0);
        attributes.dimAmount = 0.5f;
        attributes.windowAnimations = android.R.style.Animation_InputMethod;
        window.setAttributes(attributes);
        window.setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE);
    }

    private int dp(float value) {
        return Ui.dp(activity, value);
    }

    // What it holds

    /** What the sheet is about. */
    Sheet head(int icon, CharSequence name, CharSequence about) {
        LinearLayout head = Ui.line(activity);
        head.setPadding(dp(20), dp(8), dp(20), dp(10));

        if (icon != 0) {
            FrameLayout holder = new FrameLayout(activity);
            holder.setBackground(Ui.rounded(activity, Look.color(activity, R.attr.look_tint), dp(12)));
            holder.addView(Ui.icon(activity, icon, R.attr.look_text, 27), new FrameLayout.LayoutParams(dp(27), dp(27), Gravity.CENTER));
            LinearLayout.LayoutParams square = new LinearLayout.LayoutParams(dp(50), dp(50));
            square.rightMargin = dp(14);
            head.addView(holder, square);
        }
        LinearLayout texts = Ui.column(activity);
        TextView title = Ui.title(activity, name, 19);
        title.setMaxLines(2);
        title.setEllipsize(TextUtils.TruncateAt.END);
        texts.addView(title);

        if (about != null && about.length() > 0) {
            TextView detail = Ui.text(activity, about, 13.5f, R.attr.look_muted, 400);
            detail.setMaxLines(2);
            detail.setEllipsize(TextUtils.TruncateAt.MIDDLE);
            texts.addView(detail);
        }
        head.addView(texts, new LinearLayout.LayoutParams(0, -2, 1));
        panel.addView(head, panel.indexOfChild(scroller), new LinearLayout.LayoutParams(-1, -2));

        return this;
    }

    Sheet head(int title) {
        return head(0, activity.getString(title), "");
    }

    /** What follows goes together on a card of its own. */
    Sheet card() {
        into = Ui.column(activity);
        into.setBackground(Ui.filled(activity, R.attr.look_bg, dp(24)));
        into.setPadding(dp(8), dp(8), dp(8), dp(8));
        into.setClipToOutline(true);
        body.addView(into, Ui.wide(activity, body.getChildCount() == 0 ? 2 : 12));
        filled = COLUMNS;

        return this;
    }

    /** The top of a card: a name, and round buttons. */
    LinearLayout title(CharSequence name) {
        LinearLayout line = Ui.line(activity);
        line.setPadding(dp(12), 0, 0, 0);
        TextView text = Ui.title(activity, name, 17);
        text.setSingleLine();
        text.setEllipsize(TextUtils.TruncateAt.START); // the end of a host name says whose it is
        line.addView(text, new LinearLayout.LayoutParams(0, -2, 1));
        add(line, 0);

        return line;
    }

    /** One action on a whole line, with room for something at its end. */
    Ui.Row item(int icon, CharSequence label, CharSequence about, Runnable action) {
        Ui.Row row = new Ui.Row(activity).fill(icon, label, about).tap(() -> {
            dismiss();
            action.run();
        });
        row.setBackground(Ui.rounded(activity, 0, dp(16)));
        row.setPadding(dp(into == body ? 4 : 12), dp(6), dp(4), dp(6)); // below the titles and the choices, unless a card is around
        row.setMinimumHeight(dp(54));
        row.icon.setImageTintList(ColorStateList.valueOf(Look.color(activity, R.attr.look_text)));
        add(row, 0);

        return row;
    }

    Sheet item(int icon, int label, Runnable action) {
        item(icon, activity.getString(label), "", action);

        return this;
    }

    Sheet line() {
        View line = new View(activity);
        line.setBackgroundColor(Look.color(activity, R.attr.look_line));
        LinearLayout.LayoutParams thin = new LinearLayout.LayoutParams(-1, Math.max(1, dp(0.6f)));
        thin.setMargins(dp(10), dp(6), dp(10), dp(6));
        into.addView(line, thin);
        filled = COLUMNS;

        return this;
    }

    /** Buttons without a name, evenly spread. Null actions show what is not possible now. */
    LinearLayout icons() {
        LinearLayout line = Ui.line(activity);
        add(line, 0);

        return line;
    }

    void icon(LinearLayout line, int icon, int label, Runnable action) {
        View button = Ui.button(activity, icon, label, view -> {
            dismiss();
            action.run();
        });
        button.setEnabled(action != null);
        button.setAlpha(action == null ? 0.35f : 1);
        button.setBackground(Ui.rounded(activity, Look.color(activity, R.attr.look_raised), Math.min(Look.radius(activity), dp(20)))); // as the tiles
        FrameLayout cell = new FrameLayout(activity);
        cell.addView(button, new FrameLayout.LayoutParams(dp(70), dp(Ui.BUTTON_HEIGHT), Gravity.CENTER));
        line.addView(cell, new LinearLayout.LayoutParams(0, -2, 1));
    }

    /** The title of the actions that follow. */
    Sheet section(int title) {
        TextView text = Ui.text(activity, activity.getString(title), 13, R.attr.look_accent, 700);
        text.setAccessibilityHeading(true);
        text.setPadding(dp(4), dp(into.getChildCount() == 0 ? 2 : 10), 0, dp(4));
        into.addView(text);
        filled = COLUMNS; // the next one starts a new row

        return this;
    }

    /** One action: four of them side by side, always in the same columns. */
    Sheet tile(int icon, CharSequence label, Runnable action) {
        return tile(icon, label, R.attr.look_raised, R.attr.look_text, R.attr.look_text, action);
    }

    Sheet tile(int icon, int label, Runnable action) {
        return tile(icon, activity.getString(label), action);
    }

    /** One that is chosen already. */
    Sheet chosen(int icon, int label, Runnable action) {
        return tile(icon, activity.getString(label), R.attr.look_accent, R.attr.look_on_accent, R.attr.look_accent, action);
    }

    /** One that takes something away. */
    Sheet danger(int icon, int label, Runnable action) {
        return tile(icon, activity.getString(label), R.attr.look_raised, R.attr.look_warn, R.attr.look_warn, action);
    }

    /** One that does not exist yet, and says so. */
    Sheet soon(int icon, int label, int about) {
        tile(icon, activity.getString(label), () -> new Sheet(activity).head(icon, activity.getString(R.string.soon), activity.getString(about))
                .buttons(R.string.ok, () -> { }, 0).show());
        tiles.getChildAt(filled - 1).setAlpha(0.5f);

        return this;
    }

    private Sheet tile(int icon, CharSequence label, int behind, int color, int text, Runnable action) {
        if (filled == COLUMNS) {
            tiles = new LinearLayout(activity);
            tiles.setBaselineAligned(false); // or a longer label would push its icon up

            for (int i = 0; i < COLUMNS; i++) {
                tiles.addView(new View(activity), new LinearLayout.LayoutParams(0, 0, 1));
            }
            into.addView(tiles);
            filled = 0;
        }
        LinearLayout tile = Ui.column(activity);
        tile.setGravity(Gravity.CENTER_HORIZONTAL);
        tile.setPadding(dp(2), dp(6), dp(2), dp(6));
        tile.setBackground(Ui.rounded(activity, 0, dp(14)));
        tile.setAccessibilityDelegate(Ui.asButton);
        FrameLayout holder = new FrameLayout(activity);
        holder.setBackground(Ui.rounded(activity, Look.color(activity, behind), Math.min(Look.radius(activity), dp(20))));
        holder.addView(Ui.icon(activity, icon, color, 29), new FrameLayout.LayoutParams(dp(29), dp(29), Gravity.CENTER));
        tile.addView(holder, new LinearLayout.LayoutParams(dp(70), dp(58)));
        TextView name = Ui.text(activity, label, 13, text, 500);
        float room = Math.min(activity.getResources().getDisplayMetrics().widthPixels, dp(560)) / (float) COLUMNS - dp(16), longest = 0;

        for (String word : label.toString().split(" ")) {
            longest = Math.max(longest, name.getPaint().measureText(word));
        }

        if (longest > room) {
            name.setTextSize(Math.max(10, 13 * room / longest)); // rather than cutting a word
        }
        name.setGravity(Gravity.CENTER_HORIZONTAL);
        name.setMaxLines(3);
        name.setBreakStrategy(Layout.BREAK_STRATEGY_BALANCED);
        name.setHyphenationFrequency(Layout.HYPHENATION_FREQUENCY_NONE);
        name.setLineSpacing(0, 0.95f);
        LinearLayout.LayoutParams under = new LinearLayout.LayoutParams(-1, -2);
        under.topMargin = dp(5);
        tile.addView(name, under);
        tile.setOnClickListener(view -> {
            dismiss();
            action.run();
        });
        tiles.removeViewAt(filled);
        tiles.addView(tile, filled++, new LinearLayout.LayoutParams(0, -2, 1));

        return this;
    }

    /** One line of a list to choose from. */
    Sheet choice(int icon, CharSequence label, CharSequence about, boolean on, Runnable action) {
        Ui.Row row = new Ui.Row(activity).fill(icon, label, about).tap(() -> {
            dismiss();
            action.run();
        });
        row.setPadding(dp(4), dp(6), dp(8), dp(6));
        row.setMinimumHeight(dp(54));

        if (on) {
            row.end(Ui.icon(activity, R.drawable.check, R.attr.look_accent, 22));
        }
        row.setSelected(on);

        return add(row, 0);
    }

    /** A line of the properties: what, and its value. */
    Sheet fact(int name, CharSequence value) {
        LinearLayout line = new LinearLayout(activity);
        line.setPadding(dp(4), dp(7), dp(4), dp(7));
        line.addView(Ui.text(activity, activity.getString(name), 14.5f, R.attr.look_muted, 500), new LinearLayout.LayoutParams(dp(112), -2));
        TextView text = Ui.text(activity, value, 14.5f, R.attr.look_text, 600);
        text.setTextIsSelectable(true);
        line.addView(text, new LinearLayout.LayoutParams(0, -2, 1));

        return add(line, 0);
    }

    Sheet text(CharSequence text) {
        return add(Ui.text(activity, text, 15.5f, R.attr.look_text, 400), 2);
    }

    Sheet add(View view, float above) {
        into.addView(view, Ui.wide(activity, above));
        filled = COLUMNS;

        return this;
    }

    void remove(View view) {
        body.removeView(view);
    }

    void clear() {
        body.removeAllViews();
        into = body;
        filled = COLUMNS;
    }

    /** A long list instead of the usual content, always as high. */
    Sheet list(View list, int height) {
        int at = panel.indexOfChild(scroller);
        panel.removeView(scroller);
        panel.addView(scroller = list, at, new LinearLayout.LayoutParams(-1, height, 1));

        return this;
    }

    /** Between the head and the content; stays while the content scrolls. */
    void pin(View view) {
        panel.addView(view, panel.indexOfChild(scroller), new LinearLayout.LayoutParams(-1, -2));
    }

    /** The answers, at the bottom: the main one on the right, near the thumb. */
    Sheet buttons(int main, Runnable action, int other) {
        return buttons(main, action, other, this::cancel);
    }

    Sheet buttons(int main, Runnable action, int other, Runnable otherwise) {
        LinearLayout line = Ui.line(activity);
        line.setPadding(dp(16), dp(8), dp(16), dp(12));

        if (other != 0) {
            LinearLayout.LayoutParams half = new LinearLayout.LayoutParams(0, -1, 1);
            half.rightMargin = dp(10);
            line.addView(Ui.secondary(activity, other, otherwise), half);
        }
        line.addView(Ui.primary(activity, main, () -> {
            dismiss();
            action.run();
        }), new LinearLayout.LayoutParams(0, -1, 1));
        panel.addView(line, new LinearLayout.LayoutParams(-1, -2));

        return this;
    }

    /** Buttons that are more than the usual two answers. */
    void foot(View view) {
        panel.addView(view, new LinearLayout.LayoutParams(-1, -2));
    }

    /** The same, as one more card. */
    void footCard(View view) {
        view.setBackground(Ui.filled(activity, R.attr.look_bg, dp(24))); // a card like the others
        view.setPadding(dp(8), dp(8), dp(8), dp(8));
        LinearLayout.LayoutParams around = new LinearLayout.LayoutParams(-1, -2);
        around.setMargins(dp(16), dp(12), dp(16), dp(8));
        panel.addView(view, around);
    }

    // How it behaves

    Sheet whenCancelled(Runnable run) {
        setOnCancelListener(dialog -> run.run());

        return this;
    }

    Sheet whenBack(Runnable run) {
        back = run;

        return this;
    }

    @Override
    public void onBackPressed() {
        if (back != null) {
            back.run();
        } else {
            super.onBackPressed();
        }
    }

    /** With the keyboard, for this field. */
    Sheet type(EditText field) {
        typing = field;
        getWindow().setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_STATE_ALWAYS_VISIBLE | WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE);

        return this;
    }

    @Override
    public void show() {
        if (activity.isFinishing() || activity.isDestroyed()) {
            return;
        }
        super.show();

        if (typing != null) {
            typing.requestFocus();
        }
    }

    // The usual ones

    static void say(Activity activity, CharSequence title, CharSequence text) {
        new Sheet(activity).head(0, title, "").text(text).buttons(R.string.ok, () -> { }, 0).show();
    }

    static void confirm(Activity activity, CharSequence title, CharSequence text, int yes, Runnable action) {
        new Sheet(activity).head(0, title, "").text(text).buttons(yes, action, R.string.cancel).show();
    }

    /** Asks for a name or a few words. Of a file name, the extension stays unselected. */
    static void ask(Activity activity, int title, CharSequence about, String value, int yes, Consumer<String> done) {
        EditText field = Ui.field(activity, value, "");
        field.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        int dot = value.lastIndexOf('.');
        field.setSelection(0, dot > 0 ? dot : value.length());
        field.setImeOptions(EditorInfo.IME_ACTION_DONE);
        Sheet sheet = new Sheet(activity).head(0, activity.getString(title), about).add(field, 4);
        Runnable send = () -> {
            String typed = field.getText().toString().trim();

            if (!typed.isEmpty()) {
                done.accept(typed);
            }
        };
        field.setOnEditorActionListener((view, action, event) -> {
            sheet.dismiss();
            send.run();

            return true;
        });
        sheet.buttons(yes, send, R.string.cancel).type(field).show();
    }

    /** The panel itself, which follows the finger downwards. */
    private final class Panel extends LinearLayout {
        private final int slop;
        private float startX, startY;
        private boolean dragging;
        private VelocityTracker speed;

        Panel(Context context) {
            super(context);
            setOrientation(VERTICAL);
            setClickable(true); // a tap here is not a tap beside
            float r = dp(26);
            GradientDrawable shape = new GradientDrawable();
            shape.setColor(Look.color(context, R.attr.look_surface));
            shape.setCornerRadii(new float[]{r, r, r, r, 0, 0, 0, 0});
            setBackground(shape);
            slop = ViewConfiguration.get(context).getScaledTouchSlop();
        }

        private boolean pulls(MotionEvent event) {
            float down = event.getRawY() - startY;

            return down > slop && down > Math.abs(event.getRawX() - startX) && !scroller.canScrollVertically(-1);
        }

        @Override
        public boolean onInterceptTouchEvent(MotionEvent event) {
            if (event.getActionMasked() == MotionEvent.ACTION_DOWN) {
                startX = event.getRawX();
                startY = event.getRawY();
                dragging = false;
            }

            return event.getActionMasked() == MotionEvent.ACTION_MOVE && pulls(event);
        }

        @Override
        public boolean onTouchEvent(MotionEvent event) {
            if (speed == null) {
                speed = VelocityTracker.obtain();
            }
            MotionEvent onScreen = MotionEvent.obtain(event);
            onScreen.setLocation(event.getRawX(), event.getRawY()); // the panel moves under the finger
            speed.addMovement(onScreen);
            onScreen.recycle();

            switch (event.getActionMasked()) {
                case MotionEvent.ACTION_MOVE -> {
                    dragging = dragging || pulls(event);

                    if (dragging) {
                        setTranslationY(Math.max(0, event.getRawY() - startY));
                    }
                }
                case MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL -> {
                    speed.computeCurrentVelocity(1000);
                    boolean thrown = speed.getYVelocity() > dp(900);
                    speed.recycle();
                    speed = null;

                    if (dragging && (thrown || getTranslationY() > getHeight() / 3f)) {
                        animate().translationY(getHeight()).setDuration(150).withEndAction(Sheet.this::cancel);
                    } else {
                        animate().translationY(0).setDuration(150);
                    }
                }
                default -> {
                }
            }

            return true;
        }
    }
}
