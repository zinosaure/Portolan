package io.github.zinosaure.portolan;

import android.annotation.SuppressLint;
import android.app.Activity;
import android.content.Context;
import android.content.res.ColorStateList;
import android.net.Uri;
import android.text.InputType;
import android.text.TextUtils;
import android.view.Gravity;
import android.view.HapticFeedbackConstants;
import android.view.KeyEvent;
import android.view.MotionEvent;
import android.view.VelocityTracker;
import android.view.View;
import android.view.ViewConfiguration;
import android.view.inputmethod.EditorInfo;
import android.view.inputmethod.InputMethodManager;
import android.widget.AutoCompleteTextView;
import android.widget.FrameLayout;
import android.widget.ImageButton;
import android.widget.LinearLayout;
import android.widget.TextView;

/**
 * The bar at the bottom of the browser: where one is, the tabs and the menu. A tap on
 * the address edits it. Sliding the bar, from anywhere on it, changes tab: to the right for the next one, to
 * the left for the one before.
 */
final class AddressBar extends LinearLayout {
    interface Owner {
        void openTabs();

        void menu();

        void go(String typed);

        /** False when there is no tab on that side. */
        boolean step(int by);
    }

    private static final int HEIGHT = 40, RADIUS = 14;

    private final Owner owner;
    private final int slop, minimum; // to begin sliding; to change tab when it is a quick flick
    private float fromX, fromY;
    private boolean sliding, reached;
    private VelocityTracker speed;
    private final View[] around; // hidden while typing, for the room
    private final ImageButton clear;
    private final TextView host, count;
    private final AutoCompleteTextView address;
    private String url = "";

    AddressBar(Activity activity, Library library, Owner owner) {
        super(activity);
        this.owner = owner;
        setGravity(Gravity.CENTER_VERTICAL);
        setPadding(dp(4), dp(2), dp(4), dp(2));
        slop = ViewConfiguration.get(activity).getScaledTouchSlop();
        minimum = dp(260);
        paint(R.attr.look_raised);

        host = Ui.text(activity, "", 15.5f, R.attr.look_text, 600);
        host.setSingleLine();
        host.setEllipsize(TextUtils.TruncateAt.START);
        host.setGravity(Gravity.CENTER_VERTICAL);
        host.setPadding(dp(14), 0, dp(6), 0); // where the address begins too, once one types
        host.setAccessibilityDelegate(Ui.asButton);
        host.setOnClickListener(view -> edit());

        address = new AutoCompleteTextView(activity);
        address.setHint(R.string.address_hint);
        address.setSingleLine();
        address.setSelectAllOnFocus(true);
        address.setTextSize(16);
        address.setTypeface(Look.font(activity, R.attr.look_body, 500));
        address.setBackground(null);
        address.setPadding(dp(14), 0, dp(6), 0);
        address.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        address.setImeOptions(EditorInfo.IME_ACTION_GO | EditorInfo.IME_FLAG_NO_FULLSCREEN);
        address.setAdapter(new Suggestions(activity, library));
        address.setOnFocusChangeListener((view, focused) -> {
            if (!focused) {
                rest();
            }
        });
        address.setOnItemClickListener((parent, view, i, id) -> send());
        address.setOnEditorActionListener((view, action, event) -> {
            if (event == null || event.getAction() == KeyEvent.ACTION_DOWN) {
                send();
            }

            return true;
        });
        setId(View.generateViewId());
        address.setDropDownAnchor(getId());
        address.setDropDownWidth(LayoutParams.MATCH_PARENT);
        address.setDropDownBackgroundDrawable(Ui.filled(activity, R.attr.look_surface, dp(20)));
        address.setDropDownVerticalOffset(-dp(6));
        address.setVisibility(GONE);
        clear = Ui.button(activity, R.drawable.close, R.string.clear, view -> address.setText(""));
        clear.setVisibility(GONE);

        count = Ui.text(activity, "", 12, R.attr.look_text, 700);
        count.setGravity(Gravity.CENTER);
        count.setBackgroundResource(R.drawable.tabs);
        FrameLayout tabs = new FrameLayout(activity);
        tabs.addView(count, new FrameLayout.LayoutParams(dp(24), dp(24), Gravity.CENTER));
        tabs.setContentDescription(activity.getString(R.string.tabs));
        tabs.setAccessibilityDelegate(Ui.asButton);
        tabs.setBackground(Ui.rounded(activity, 0, dp(RADIUS)));
        tabs.setOnClickListener(view -> owner.openTabs());
        View menu = Ui.button(activity, R.drawable.more, R.string.menu, view -> owner.menu());

        LayoutParams button = new LayoutParams(dp(Ui.BUTTON_WIDTH), dp(HEIGHT));

        clear.setPadding(dp(10), dp(7), dp(10), dp(7));
        menu.setPadding(dp(5), dp(7), dp(5), dp(7));
        addView(host, new LayoutParams(0, dp(HEIGHT), 1));
        addView(address, new LayoutParams(0, dp(HEIGHT), 1));
        addView(clear, button);
        // Close to each other, and wide enough for a finger all the same.
        addView(tabs, new LayoutParams(dp(38), dp(HEIGHT)));
        addView(menu, new LayoutParams(dp(36), dp(HEIGHT)));
        around = new View[]{host, tabs, menu};
    }

    private int dp(float value) {
        return Ui.dp(getContext(), value);
    }

    private void paint(int color) {
        setBackground(Ui.filled(getContext(), color, dp(RADIUS)));
    }

    void show(Tab tab, int tabs, Exits exits) {
        url = tab.url.equals(Browser.HOME) || !tab.url.matches("(?i)https?://.*") ? "" : tab.url;
        String name = url.isEmpty() ? null : Uri.parse(url).getHost();
        host.setText(name == null ? getContext().getString(R.string.address_hint) : name.replaceFirst("^www\\.", ""));
        boolean elsewhere = exits.way() != null && exits.way() != Exits.Way.PLAIN; // through a VPN: the name of the site has the colour that says so
        host.setTextColor(Look.color(getContext(), name == null ? R.attr.look_muted : elsewhere ? R.attr.look_accent : R.attr.look_text));
        host.setContentDescription((name == null ? getContext().getString(R.string.address_hint) : url) + (elsewhere ? ", " + exits.label() : ""));
        count.setText(String.valueOf(tabs));

        if (tab.secret) {
            setBackground(Ui.rounded(getContext(), getContext().getColor(R.color.secret), dp(RADIUS)));
        } else {
            paint(R.attr.look_raised);
        }
    }

    boolean editing() {
        return address.getVisibility() == VISIBLE;
    }

    private void edit() {
        for (View one : around) {
            one.setVisibility(GONE);
        }
        address.setVisibility(VISIBLE);
        clear.setVisibility(VISIBLE);
        address.setText(url, false);
        address.requestFocus();
        address.selectAll();
        getContext().getSystemService(InputMethodManager.class).showSoftInput(address, 0);
    }

    /** Back to what the page is; what was typed and not sent is dropped. */
    void rest() {
        if (!editing()) {
            return;
        }
        address.dismissDropDown();
        address.setVisibility(GONE);
        clear.setVisibility(GONE);

        for (View one : around) {
            one.setVisibility(VISIBLE);
        }
        getContext().getSystemService(InputMethodManager.class).hideSoftInputFromWindow(getWindowToken(), 0);
    }

    private void send() {
        String typed = address.getText().toString().trim();
        rest();

        if (!typed.isEmpty()) {
            owner.go(typed);
        }
    }

    // Sliding

    @Override
    public boolean onInterceptTouchEvent(MotionEvent event) {
        if (editing()) {
            return false;
        }
        follow(event);

        return sliding;
    }

    @Override
    @SuppressLint("ClickableViewAccessibility") // the taps are for what is on the bar
    public boolean onTouchEvent(MotionEvent event) {
        if (editing()) {
            return false;
        }
        follow(event);

        return true;
    }

    /** A short way is enough, or a quick flick. */
    private void follow(MotionEvent event) {
        if (event.getActionMasked() == MotionEvent.ACTION_DOWN) {
            fromX = event.getRawX();
            fromY = event.getRawY();
            sliding = reached = false;

            if (speed != null) {
                speed.recycle();
            }
            speed = VelocityTracker.obtain();
        }

        if (speed == null) {
            return;
        }
        speed.addMovement(event);
        float way = event.getRawX() - fromX;

        switch (event.getActionMasked()) {
            case MotionEvent.ACTION_MOVE -> {
                sliding = sliding || Math.abs(way) > slop && Math.abs(way) > Math.abs(event.getRawY() - fromY);

                if (!sliding) {
                    return;
                }
                host.setTranslationX(way * 0.6f);
                host.setAlpha(Math.max(0.35f, 1 - Math.abs(way) / dp(160)));
                boolean enough = Math.abs(way) > dp(30);

                if (enough && !reached) {
                    performHapticFeedback(HapticFeedbackConstants.CLOCK_TICK); // letting go now changes tab
                }
                reached = enough;
            }
            case MotionEvent.ACTION_UP -> {
                speed.computeCurrentVelocity(1000);
                boolean flicked = Math.abs(speed.getXVelocity()) > minimum && speed.getXVelocity() * way > 0;

                if (sliding) {
                    end((reached || flicked) && owner.step(way > 0 ? 1 : -1), way);
                }
                forget();
            }
            case MotionEvent.ACTION_CANCEL -> {
                if (sliding) {
                    end(false, way);
                }
                forget();
            }
            default -> {
            }
        }
    }

    private void forget() {
        sliding = false;
        speed.recycle();
        speed = null;
    }

    /** The new address comes in from the other side, or the same one returns. */
    private void end(boolean changed, float way) {
        if (changed) {
            host.setTranslationX(-Math.signum(way) * dp(90));
        }
        host.animate().translationX(0).alpha(1).setDuration(180);
    }
}
