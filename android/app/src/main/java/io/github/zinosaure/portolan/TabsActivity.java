package io.github.zinosaure.portolan;

import android.content.Intent;
import android.content.res.ColorStateList;
import android.graphics.drawable.GradientDrawable;
import android.os.Bundle;
import android.view.Gravity;
import android.view.View;
import android.widget.FrameLayout;
import android.widget.ImageButton;
import android.widget.LinearLayout;
import android.widget.TextView;

import java.util.List;
import java.util.stream.Collectors;

/** The open tabs: the usual ones, and apart from them the private ones. */
public final class TabsActivity extends ListScreen {
    private Browser browser;
    private TextView count;
    private boolean secret;

    @Override
    protected void onCreate(Bundle state) {
        browser = Browser.get(this);
        secret = browser.current() != null && browser.current().secret;
        super.onCreate(state);
        LinearLayout bar = Ui.line(this);
        bar.setPadding(Ui.dp(this, 10), Ui.dp(this, 6), Ui.dp(this, 10), Ui.dp(this, 8));
        slot(bar, Ui.button(this, R.drawable.history, R.string.closed_tabs, view -> closed()));
        slot(bar, Ui.button(this, R.drawable.broom, R.string.clear_data, view -> LibraryActivity.clear(this, browser, this::refresh)));
        ImageButton more = Ui.button(this, R.drawable.plus, R.string.new_tab, view -> open(secret));
        more.setImageTintList(ColorStateList.valueOf(Look.color(this, R.attr.look_on_accent)));
        more.setBackground(Ui.rounded(this, Look.color(this, R.attr.look_accent), Ui.dp(this, 16)));
        LinearLayout.LayoutParams middle = new LinearLayout.LayoutParams(Ui.dp(this, 74), Ui.dp(this, 54));
        bar.addView(more, middle);
        count = square(R.attr.look_text);
        FrameLayout back = new FrameLayout(this);
        back.addView(count, new FrameLayout.LayoutParams(Ui.dp(this, 26), Ui.dp(this, 26), Gravity.CENTER));
        back.setContentDescription(getString(R.string.back_to_page));
        back.setAccessibilityDelegate(Ui.asButton);
        back.setBackground(Ui.rounded(this, 0, Ui.dp(this, 14)));
        back.setOnClickListener(view -> finish());
        slot(bar, back);
        slot(bar, Ui.button(this, R.drawable.close_all, R.string.close_tabs, view -> closeAll()));
        root.addView(bar);
    }

    private void slot(LinearLayout bar, View button) {
        bar.addView(button, new LinearLayout.LayoutParams(0, Ui.dp(this, Ui.BUTTON_HEIGHT), 1));
    }

    private TextView square(int color) {
        TextView square = Ui.text(this, "", 12.5f, color, 700);
        square.setGravity(Gravity.CENTER);
        GradientDrawable shape = new GradientDrawable();
        shape.setStroke(Ui.dp(this, 2), Look.color(this, color));
        shape.setCornerRadius(Ui.dp(this, 6));
        square.setBackground(shape);

        return square;
    }

    private int how(boolean secret) {
        return (int) browser.tabs().stream().filter(tab -> tab.secret == secret).count();
    }

    @Override
    View top() {
        count.setText(String.valueOf(how(secret)));
        LinearLayout line = Ui.line(this);
        line.setPadding(Ui.dp(this, 6), Ui.dp(this, 8), Ui.dp(this, 6), Ui.dp(this, 6));
        line.addView(Ui.button(this, R.drawable.search, R.string.search, view -> search(true)));
        LinearLayout both = Ui.line(this);
        both.setBackground(Ui.filled(this, R.attr.look_raised, Ui.dp(this, 16)));
        both.setPadding(Ui.dp(this, 3), Ui.dp(this, 3), Ui.dp(this, 3), Ui.dp(this, 3));
        TextView usual = square(secret ? R.attr.look_text : R.attr.look_on_accent);
        usual.setText(String.valueOf(how(false)));
        both.addView(side(usual, R.string.usual_tabs, false));
        both.addView(side(Ui.icon(this, R.drawable.incognito, secret ? R.attr.look_on_accent : R.attr.look_text, 26), R.string.secret_tabs, true));
        FrameLayout centre = new FrameLayout(this);
        centre.addView(both, new FrameLayout.LayoutParams(-2, -2, Gravity.CENTER));
        line.addView(centre, new LinearLayout.LayoutParams(0, -2, 1));
        line.addView(Ui.button(this, R.drawable.more, R.string.menu, view -> menu()));

        if (!browser.exits.choice()) {
            return line;
        }
        LinearLayout all = Ui.column(this), card = Ui.card(this);
        Exits.Way way = browser.exits.last();
        card.addView(new Ui.Row(this).fill(way == Exits.Way.PLAIN ? R.drawable.phone : way == Exits.Way.HOME ? R.drawable.key : R.drawable.globe,
                getString(R.string.exit_which), browser.exits.label()).end(Ui.chevron(this)).tap(this::changeExit));
        LinearLayout.LayoutParams around = Ui.wide(this, 2);
        around.setMargins(Ui.dp(this, 16), Ui.dp(this, 2), Ui.dp(this, 16), Ui.dp(this, 6));
        all.addView(line);
        all.addView(card, around);

        return all;
    }

    private void changeExit() {
        new ExitSheet(this, browser.exits, this::finish).show("").setOnDismissListener(sheet -> refresh());
    }

    private View side(View picture, int label, boolean which) {
        FrameLayout side = new FrameLayout(this);
        boolean on = secret == which;
        side.setBackground(Ui.rounded(this, on ? Look.color(this, R.attr.look_accent) : 0, Ui.dp(this, 13)));
        side.addView(picture, new FrameLayout.LayoutParams(Ui.dp(this, 26), Ui.dp(this, 26), Gravity.CENTER));
        side.setContentDescription(getString(label));
        side.setSelected(on);
        side.setAccessibilityDelegate(Ui.asButton);
        side.setOnClickListener(view -> {
            secret = which;
            refresh();
        });
        side.setLayoutParams(new LinearLayout.LayoutParams(Ui.dp(this, 62), Ui.dp(this, 42)));

        return side;
    }

    private void open(boolean secret) {
        browser.open(Browser.HOME, secret);
        finish();
    }

    private void menu() {
        new Sheet(this).card()
                .item(R.drawable.home, R.string.app_home, () -> {
                    startActivity(new Intent(this, HomeActivity.class).addFlags(Intent.FLAG_ACTIVITY_REORDER_TO_FRONT));
                    finish();
                })
                .item(R.drawable.plus, R.string.new_tab, () -> open(false))
                .item(R.drawable.incognito, R.string.new_secret_tab, () -> open(true))
                .item(R.drawable.history, R.string.closed_tabs, this::closed)
                .item(R.drawable.close_all, R.string.close_tabs, this::closeAll)
                .item(R.drawable.broom, R.string.clear_data, () -> LibraryActivity.clear(this, browser, this::refresh)).show();
    }

    private void closeAll() {
        int all = how(secret);

        if (all == 0) {
            return;
        }
        Sheet.confirm(this, getString(R.string.close_tabs), getResources().getQuantityString(secret ? R.plurals.close_secret : R.plurals.close_usual, all, all),
                R.string.close, () -> {
                    browser.closeAll(secret);
                    refresh();
                });
    }

    /** Those closed since the app started. */
    private void closed() {
        Sheet sheet = new Sheet(this).head(R.drawable.history, getString(R.string.closed_tabs), browser.closed().isEmpty() ? getString(R.string.nothing_here) : "");

        for (Tab tab : browser.closed()) {
            sheet.choice(R.drawable.globe, tab.label(this), tab.url, false, () -> {
                browser.reopen(tab);
                finish();
            });
        }
        sheet.show();
    }

    @Override
    List<Entry> load() {
        return browser.tabs().stream().filter(tab -> tab.secret == secret).map(tab -> new Entry(tab.secret ? R.drawable.incognito : R.drawable.globe,
                tab.secret ? null : browser.favicons.of(tab.url), tab.label(this), tab.url, tab == browser.current(), () -> {
            browser.select(tab);
            finish();
        }, () -> browser.close(tab), null)).collect(Collectors.toList());
    }
}
