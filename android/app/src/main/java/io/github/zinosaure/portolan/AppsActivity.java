package io.github.zinosaure.portolan;

import android.content.Intent;
import android.os.Bundle;
import android.view.View;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/** The applications of the current server that can be opened here. */
public final class AppsActivity extends LockedActivity {
    private Server server;
    private LinearLayout content;
    private View add;
    private boolean ready;

    @Override
    Places part() {
        return Places.APPS;
    }

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        server = new Server(this);
        Ui.Header header = new Ui.Header(this, getString(R.string.apps));
        content = Ui.column(this);
        content.setPadding(Ui.dp(this, 16), 0, Ui.dp(this, 16), Ui.dp(this, 16));
        ScrollView scroll = new ScrollView(this);
        scroll.addView(content);
        LinearLayout foot = Ui.column(this);
        foot.setPadding(Ui.dp(this, 16), Ui.dp(this, 6), Ui.dp(this, 16), Ui.dp(this, 10));
        foot.addView(Ui.primary(this, R.string.app_add_one, () -> Sheet.confirm(this, getString(R.string.app_add_one), getString(R.string.app_add_how), R.string.open_files,
                () -> startActivity(new Intent(this, FilesActivity.class)))), Ui.wide(this, 0));
        foot.setVisibility(View.GONE);
        add = foot;
        LinearLayout root = Ui.column(this);
        root.setFitsSystemWindows(true);
        root.addView(header);
        root.addView(scroll, new LinearLayout.LayoutParams(-1, 0, 1));
        root.addView(foot);
        setContentView(root);
        header.say(server.name());
    }

    @Override
    void unlocked() {
        ready = true;
        look();
    }

    @Override
    protected void onStart() {
        super.onStart();

        if (ready) {
            look();
        }
    }

    static int icon(String kind) {
        return switch (kind == null ? "" : kind) {
            case "code" -> R.drawable.terminal;
            case "text" -> R.drawable.file;
            case "picture" -> R.drawable.image;
            case "web" -> R.drawable.globe;
            default -> R.drawable.pc;
        };
    }

    private void look() {
        if (content.getChildCount() == 0) {
            note(getString(R.string.loading));
        }
        server.<JSONObject>call("apps", new JSONObject(), answer -> show(answer.optJSONArray("apps"), answer.optBoolean("adds")), error -> {
            content.removeAllViews();
            note(error);
        });
    }

    private void note(String text) {
        TextView note = Ui.text(this, text, 15, R.attr.look_muted, 400);
        note.setPadding(Ui.dp(this, 4), Ui.dp(this, 10), Ui.dp(this, 4), Ui.dp(this, 10));
        content.addView(note);
    }

    private void show(JSONArray apps, boolean adds) {
        if (isDestroyed()) {
            return;
        }
        content.removeAllViews();
        add.setVisibility(adds ? View.VISIBLE : View.GONE);

        if (apps == null || apps.length() == 0) {
            note(getString(adds ? R.string.app_add_how : R.string.apps_none));

            return;
        }
        LinearLayout card = Ui.card(this);

        for (int i = 0; i < apps.length(); i++) {
            JSONObject app = apps.optJSONObject(i);
            String error = app.optString("error"), name = app.optString("name");
            boolean running = app.optBoolean("running");
            Ui.Row row = new Ui.Row(this).fill(icon(app.optString("kind")), name, !error.isEmpty() ? error : getString(running ? R.string.app_running : R.string.app_ready));

            if (!error.isEmpty()) {
                row.detail.setTextColor(Look.color(this, R.attr.look_warn));
            } else {
                row.tap(() -> RemoteActivity.open(this, server, app.optString("id"), name, app.optString("kind")));
            }

            if (running || app.optBoolean("added")) {
                row.menu(() -> menu(app));
            } else {
                row.end(Ui.chevron(this));
            }
            card.addView(row);
        }
        content.addView(card, Ui.wide(this, 12));
        note(getString(R.string.apps_side));
    }

    private void menu(JSONObject app) {
        String name = app.optString("name"), id = app.optString("id");
        boolean running = app.optBoolean("running");
        Sheet sheet = new Sheet(this).head(icon(app.optString("kind")), name, getString(running ? R.string.app_running : R.string.app_ready));
        sheet.item(R.drawable.open, R.string.open, () -> RemoteActivity.open(this, server, id, name, app.optString("kind")));

        if (running) {
            sheet.item(R.drawable.close, R.string.app_quit, () -> Sheet.confirm(this, getString(R.string.app_quit), getString(R.string.app_quit_sure, name),
                    R.string.app_quit_yes, () -> tell("closeapp", id)));
        }

        if (app.optBoolean("added")) {
            sheet.item(R.drawable.trash, R.string.app_remove, () -> Sheet.confirm(this, getString(R.string.app_remove), getString(R.string.app_remove_sure, name),
                    R.string.remove, () -> tell("removeapp", id)));
        }
        sheet.show();
    }

    private void tell(String what, String app) {
        try {
            server.call(what, new JSONObject().put("app", app), done -> {
                RemoteActivity.gone(this, server, app);
                look();
            }, error -> Toast.makeText(this, error, Toast.LENGTH_LONG).show());
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
    }
}
