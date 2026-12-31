package io.github.zinosaure.portolan;

import android.content.res.ColorStateList;
import android.view.Gravity;
import android.view.View;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.TextView;

import org.json.JSONObject;

import java.text.Collator;
import java.util.ArrayList;
import java.util.List;

/** Asks which way to go out, then the country. The panel stays until the way is open. */
final class ExitSheet {
    private final BaseActivity activity;
    private final Exits exits;
    private final Runnable gone;
    private final Exits.Way before; // null: nothing loads without an answer
    private final Sheet sheet;

    /** Gone: there was no answer, and one was needed. */
    ExitSheet(BaseActivity activity, Exits exits, Runnable gone) {
        this.activity = activity;
        this.exits = exits;
        this.gone = gone;
        before = exits.open() ? exits.way() : null;
        sheet = new Sheet(activity).head(R.drawable.globe, activity.getString(R.string.exit_which), activity.getString(R.string.exit_about));
        sheet.whenCancelled(this::cancelled);
    }

    Sheet show(String problem) {
        ways(problem);
        sheet.show();

        return sheet;
    }

    private void cancelled() {
        if (before == null || exits.way() == null) {
            exits.close();
            gone.run();
        } else if (before == Exits.Way.PLAIN && exits.way() != before) { // the VPN had been turned on to ask the server
            exits.plain(() -> { }, error -> { });
        } else {
            exits.forget();
        }
    }

    /** One line for each, however many there are. */
    private void ways(String problem) {
        Server server = new Server(activity);
        sheet.clear();
        way(Exits.Way.PLAIN, R.drawable.phone, activity.getString(R.string.exit_plain), R.string.exit_plain_about, this::plain);

        if (Vpn.known(server)) {
            way(Exits.Way.HOME, R.drawable.home, activity.getString(R.string.exit_home), R.string.exit_home_about, () -> {
                waiting(activity.getString(R.string.exit_to_home));
                exits.home(activity, this::done, this::failed);
            });
        }

        for (String name : Exits.gluetuns(server)) {
            way(Exits.Way.GLUETUN, R.drawable.globe, name, R.string.exit_gluetun_about, () -> countries(name));
        }

        if (!problem.isEmpty()) {
            TextView said = Ui.text(activity, problem, 14.5f, R.attr.look_warn, 600);
            said.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
            sheet.add(said, 12);
        }
        sheet.add(Ui.space(activity, 8), 0);
    }

    private void way(Exits.Way way, int icon, String name, int about, Runnable choose) {
        boolean now = exits.chosen(way, name);
        Ui.Row row = new Ui.Row(activity).fill(icon, name, activity.getString(about)).tap(choose);
        row.setPadding(dp(16), dp(10), dp(16), dp(10));
        row.setBackground(Ui.rounded(activity, Look.color(activity, now ? R.attr.look_accent : R.attr.look_raised), Math.min(Look.radius(activity), dp(20))));
        row.setSelected(now);
        row.setContentDescription(name + ", " + activity.getString(about));
        row.setAccessibilityDelegate(Ui.asButton);

        if (now) {
            int color = Look.color(activity, R.attr.look_on_accent);
            row.icon.setImageTintList(ColorStateList.valueOf(color));
            row.title.setTextColor(color);
            row.detail.setTextColor(color);
            row.end(Ui.icon(activity, R.drawable.check, R.attr.look_on_accent, 22));
        }
        sheet.add(row, 8);
    }

    private int dp(float value) {
        return Ui.dp(activity, value);
    }

    private void waiting(String what) {
        sheet.clear();
        ProgressBar turning = new ProgressBar(activity);
        LinearLayout middle = Ui.column(activity);
        middle.setGravity(Gravity.CENTER_HORIZONTAL);
        middle.addView(turning, new LinearLayout.LayoutParams(dp(44), dp(44)));
        TextView text = Ui.text(activity, what, 15.5f, R.attr.look_text, 500);
        text.setGravity(Gravity.CENTER_HORIZONTAL);
        text.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        middle.addView(text, Ui.wide(activity, 14));
        sheet.add(middle, 20);
        sheet.add(Ui.space(activity, 28), 0);
    }

    private void done() {
        if (sheet.isShowing()) {
            sheet.dismiss();
        }
    }

    private void failed(String problem) {
        if (sheet.isShowing()) {
            ways(problem);
        }
    }

    private void plain() {
        Runnable go = () -> {
            waiting(activity.getString(R.string.loading));
            exits.plain(this::done, this::failed);
        };

        if (Vpn.get(activity).up() && TerminalService.any()) { // it goes through the same VPN
            Sheet.confirm(activity, activity.getString(R.string.exit_plain), activity.getString(R.string.exit_terminal), R.string.stop_vpn, go);
        } else {
            go.run();
        }
    }

    // The countries

    private void countries(String name) {
        waiting(activity.getString(R.string.exit_to_gluetun));
        exits.countries(activity, name, answer -> {
            if (!sheet.isShowing()) {
                return;
            }
            JSONObject exit = answer.optJSONObject("exit");

            if (exit == null) { // it had one yesterday
                failed(activity.getString(R.string.exit_no_gluetun));

                return;
            }
            choose(name, exit.optString("country"), Server.strings(exit.optJSONArray("countries")));
        }, this::failed);
    }

    private void choose(String name, String current, List<String> all) {
        if (all.isEmpty()) { // set up without a list: there is only where it is
            go(name, current);

            return;
        }
        sheet.clear();
        List<String> lately = new ArrayList<>(exits.lately());
        lately.retainAll(all);

        if (!lately.isEmpty()) {
            sheet.section(R.string.exit_lately);
            lately.forEach(one -> row(name, one, one.equals(current)));
        }
        sheet.section(R.string.exit_all);
        List<String> rest = new ArrayList<>(all);
        rest.removeAll(lately);
        Collator order = Collator.getInstance();
        rest.sort((one, other) -> order.compare(Exits.named(one), Exits.named(other)));
        rest.forEach(one -> row(name, one, one.equals(current)));
    }

    private void row(String name, String country, boolean current) {
        Ui.Row row = new Ui.Row(activity).fill(R.drawable.globe, Exits.named(country), "").tap(() -> go(name, country));
        row.setPadding(dp(4), dp(6), dp(8), dp(6));
        row.setMinimumHeight(dp(52));
        row.setSelected(current);

        if (current) { // no need to wait for that one
            row.end(Ui.icon(activity, R.drawable.check, R.attr.look_accent, 22));
        }
        sheet.add(row, 0);
    }

    private void go(String name, String country) {
        waiting(country.isEmpty() ? activity.getString(R.string.exit_to_gluetun) : activity.getString(R.string.exit_to_country, Exits.named(country)));
        exits.gluetun(name, country, this::done, this::failed);
    }
}
