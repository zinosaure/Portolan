package io.github.zinosaure.portolan;

import android.app.NotificationManager;
import android.app.UiModeManager;
import android.content.Intent;
import android.net.Uri;
import android.os.Bundle;
import android.provider.Settings;
import android.view.Gravity;
import android.view.View;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;

import org.json.JSONObject;

import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;

public final class SettingsActivity extends BaseActivity {
    private LinearLayout content;
    private Server server;

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        server = new Server(this);
        content = Ui.column(this);
        content.setPadding(Ui.dp(this, 16), 0, Ui.dp(this, 16), Ui.dp(this, 24));
        ScrollView scroll = new ScrollView(this);
        scroll.addView(content);
        LinearLayout root = Ui.column(this);
        root.setFitsSystemWindows(true);
        root.addView(new Ui.Header(this, getString(R.string.settings)));
        root.addView(scroll, new LinearLayout.LayoutParams(-1, 0, 1));
        root.addView(footer());
        setContentView(root);
        fill();
    }

    @Override
    protected void onRestart() {
        super.onRestart();
        fill(); // the notifications may have been switched on meanwhile
    }

    /** Always there, below what scrolls. */
    private View footer() {
        LinearLayout line = Ui.line(this);
        line.setGravity(Gravity.CENTER);
        line.setPadding(Ui.dp(this, 8), Ui.dp(this, 2), Ui.dp(this, 8), Ui.dp(this, 2));
        line.addView(Ui.text(this, getString(R.string.version, BuildConfig.VERSION_NAME), 13.5f, R.attr.look_muted, 500));
        link(line, R.string.source_code, "https://github.com/zinosaure/Portolan");
        link(line, R.string.coffee, "https://buymeacoffee.com/zinosaure");

        return line;
    }

    private void link(LinearLayout line, int name, String address) {
        line.addView(Ui.text(this, " · ", 13.5f, R.attr.look_muted, 500));
        TextView link = Ui.text(this, getString(name), 13.5f, R.attr.look_accent, 600);
        link.setGravity(Gravity.CENTER);
        link.setMinHeight(Ui.dp(this, 44));
        link.setPadding(Ui.dp(this, 4), 0, Ui.dp(this, 4), 0);
        link.setBackground(Ui.rounded(this, 0, Ui.dp(this, 10)));
        link.setAccessibilityDelegate(Ui.asButton);
        link.setOnClickListener(view -> startActivity(new Intent(Intent.ACTION_VIEW, Uri.parse(address), this, MainActivity.class)));
        line.addView(link);
    }

    private void section(int title) {
        TextView text = Ui.text(this, getString(title), 14, R.attr.look_accent, 700);
        text.setAccessibilityHeading(true);
        text.setPadding(Ui.dp(this, 4), Ui.dp(this, 22), 0, Ui.dp(this, 8));
        content.addView(text);
    }

    private Ui.Row row(LinearLayout card, int icon, int title, String about, Runnable tap) {
        Ui.Row row = new Ui.Row(this).fill(icon, getString(title), about).tap(tap);
        row.detail.setSingleLine(false);
        card.addView(row);

        return row;
    }

    private void mark(Ui.Row row, boolean on) {
        row.setSelected(on);
        View check = Ui.icon(this, R.drawable.check, R.attr.look_accent, 24);
        check.setVisibility(on ? View.VISIBLE : View.INVISIBLE);
        row.end(check);
        row.setPadding(row.getPaddingLeft(), row.getPaddingTop(), Ui.dp(this, 16), row.getPaddingBottom());
    }

    private void fill() {
        content.removeAllViews();
        section(R.string.look);
        LinearLayout looks = Ui.card(this);

        for (Look look : Look.values()) {
            mark(row(looks, look == Look.CONTROL ? R.drawable.pc : look == Look.TILES ? R.drawable.home : R.drawable.play, look.title,
                    getString(look.about), () -> {
                        look.choose(this);
                        recreate();
                    }), look == Look.current(this));
        }
        content.addView(looks);

        section(R.string.brightness);
        LinearLayout nights = Ui.card(this);
        int[][] modes = {{UiModeManager.MODE_NIGHT_AUTO, R.string.night_auto}, {UiModeManager.MODE_NIGHT_NO, R.string.night_no},
                {UiModeManager.MODE_NIGHT_YES, R.string.night_yes}};

        for (int[] mode : modes) {
            mark(row(nights, R.drawable.settings, mode[1], "", () -> {
                Look.setNight(this, mode[0]);
                fill();
            }), Look.night(this) == mode[0]);
        }
        content.addView(nights);

        section(R.string.my_servers);
        LinearLayout servers = Ui.card(this);

        for (Server one : Server.all(this)) {
            Ui.Row row = new Ui.Row(this).fill(R.drawable.pc, one.name(), Servers.addresses(one)).tap(() -> Servers.menu(this, one, this::fill));
            row.detail.setSingleLine(false);
            servers.addView(row);
            mark(row, one.current());
        }
        row(servers, R.drawable.plus, server.paired() ? R.string.pair_another : R.string.pair_this_phone,
                server.paired() ? "" : getString(R.string.status_unpaired), () -> Pairing.open(this, null));
        content.addView(servers);

        if (server.paired()) {
            section(R.string.elsewhere);
            LinearLayout friends = Ui.card(this);
            row(friends, R.drawable.friends, R.string.friends, getString(R.string.friends_about), () -> startActivity(new Intent(this, FriendsActivity.class)));
            row(friends, R.drawable.cloud, R.string.clouds, getString(R.string.clouds_about), () -> startActivity(new Intent(this, CloudsActivity.class)));
            content.addView(friends);
        }

        section(R.string.this_phone);
        LinearLayout phone = Ui.card(this);
        row(phone, R.drawable.lock, R.string.lock_now, getString(R.string.lock_now_about), () -> {
            LockedActivity.lock();

            for (Server one : Server.all(this)) {
                one.call("lock", new JSONObject(), done -> { }, error -> { });
            }
            Toast.makeText(this, R.string.locked_now, Toast.LENGTH_SHORT).show();
        });
        boolean told = getSystemService(NotificationManager.class).areNotificationsEnabled();
        row(phone, R.drawable.bell, R.string.notifications, getString(told ? R.string.notifications_on : R.string.notifications_off), () ->
                startActivity(new Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS).putExtra(Settings.EXTRA_APP_PACKAGE, getPackageName())));
        content.addView(phone);

        section(R.string.about);
        LinearLayout about = Ui.card(this);
        Ui.Row news = new Ui.Row(this).fill(R.drawable.download, getString(R.string.check_update),
                Updater.known() == null ? getString(R.string.check_github) : getString(R.string.update_found, Updater.known().name()));
        news.detail.setSingleLine(false);
        about.addView(news.tap(() -> lookForUpdate(news)));
        row(about, R.drawable.info, R.string.licences, "", this::licences);
        content.addView(about);
    }

    private void lookForUpdate(Ui.Row row) {
        row.detail.setText(R.string.checking);
        Updater.look(this, found -> {
            if (isDestroyed()) {
                return;
            }

            if (found == null) {
                row.detail.setText(getString(R.string.up_to_date, BuildConfig.VERSION_NAME));

                return;
            }
            row.detail.setText(getString(R.string.update_found, found.name()));
            Updater.offer(this, found);
        }, row.detail::setText);
    }

    private void licences() {
        try (InputStream file = getAssets().open("notices.txt")) {
            Sheet.say(this, getString(R.string.licences), new String(file.readAllBytes(), StandardCharsets.UTF_8));
        } catch (IOException e) {
            throw new IllegalStateException(e); // it is in the APK
        }
    }
}
