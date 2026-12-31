package io.github.zinosaure.portolan;

import android.content.Context;
import android.view.Gravity;
import android.view.KeyEvent;
import android.view.View;
import android.widget.HorizontalScrollView;
import android.widget.LinearLayout;
import android.widget.TextView;

/** The keys that the keyboard of a phone does not have, in one line, for the terminal and the applications. */
final class KeyBar extends HorizontalScrollView {
    interface Hands {
        void press(int code);

        void type(String text);

        boolean ctrl();

        boolean alt();

        void toggleCtrl();

        void toggleAlt();
    }

    private final LinearLayout keys;

    KeyBar(Context context) {
        super(context);
        setHorizontalScrollBarEnabled(false);
        setFillViewport(true);
        keys = Ui.line(context);
        keys.setPadding(Ui.dp(context, 6), Ui.dp(context, 5), Ui.dp(context, 6), Ui.dp(context, 5));
        addView(keys);
    }

    TextView key(String shown, int label, boolean held, Runnable press) {
        Context context = getContext();
        TextView key = Ui.text(context, shown, 14, held ? R.attr.look_on_accent : R.attr.look_text, 600);
        key.setGravity(Gravity.CENTER);
        key.setMinWidth(Ui.dp(context, 44));
        key.setMinHeight(Ui.dp(context, 40));
        key.setPadding(Ui.dp(context, 10), 0, Ui.dp(context, 10), 0);
        key.setBackground(Ui.rounded(context, Look.color(context, held ? R.attr.look_accent : R.attr.look_raised), Ui.dp(context, 10)));
        key.setAccessibilityDelegate(Ui.asButton);

        if (label != 0) {
            key.setContentDescription(context.getString(label));
        }
        key.setOnClickListener(one -> press.run());
        LinearLayout.LayoutParams size = new LinearLayout.LayoutParams(-2, -2);
        size.setMargins(Ui.dp(context, 2), 0, Ui.dp(context, 2), 0);
        keys.addView(key, size);

        return key;
    }

    /** Something else, in the place of the keys. */
    void only(View view) {
        clear();
        keys.addView(view, new LinearLayout.LayoutParams(-1, -2, 1));
    }

    void clear() {
        keys.removeAllViews();
    }

    /** After what is there. */
    void fill(Hands hands) {
        key("Esc", 0, false, () -> hands.press(KeyEvent.KEYCODE_ESCAPE));
        key("Tab", 0, false, () -> hands.press(KeyEvent.KEYCODE_TAB));
        key("Ctrl", 0, hands.ctrl(), hands::toggleCtrl);
        key("Alt", 0, hands.alt(), hands::toggleAlt);
        key("←", R.string.key_left, false, () -> hands.press(KeyEvent.KEYCODE_DPAD_LEFT));
        key("↓", R.string.key_down, false, () -> hands.press(KeyEvent.KEYCODE_DPAD_DOWN));
        key("↑", R.string.key_up, false, () -> hands.press(KeyEvent.KEYCODE_DPAD_UP));
        key("→", R.string.key_right, false, () -> hands.press(KeyEvent.KEYCODE_DPAD_RIGHT));

        for (String one : new String[]{"/", "-", "|", "~", "$", "*"}) {
            key(one, 0, false, () -> hands.type(one));
        }
        key("Home", 0, false, () -> hands.press(KeyEvent.KEYCODE_MOVE_HOME));
        key("End", 0, false, () -> hands.press(KeyEvent.KEYCODE_MOVE_END));
        key("PgUp", 0, false, () -> hands.press(KeyEvent.KEYCODE_PAGE_UP));
        key("PgDn", 0, false, () -> hands.press(KeyEvent.KEYCODE_PAGE_DOWN));

        for (int i = 1; i <= 12; i++) {
            int code = KeyEvent.KEYCODE_F1 + i - 1;
            key("F" + i, 0, false, () -> hands.press(code));
        }
    }
}
