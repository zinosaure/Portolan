package io.github.zinosaure.portolan;

import android.content.Intent;
import android.os.Bundle;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/** The clouds that the current server opens. See server/clouds.go. */
public final class CloudsActivity extends BaseActivity {
    private Server server;
    private LinearLayout content;

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        server = new Server(this);
        Ui.Header header = new Ui.Header(this, getString(R.string.clouds));
        content = Ui.column(this);
        content.setPadding(Ui.dp(this, 16), 0, Ui.dp(this, 16), Ui.dp(this, 16));
        ScrollView scroll = new ScrollView(this);
        scroll.addView(content);
        LinearLayout foot = Ui.column(this);
        foot.setPadding(Ui.dp(this, 16), Ui.dp(this, 6), Ui.dp(this, 16), Ui.dp(this, 10));
        foot.addView(Ui.primary(this, R.string.cloud_add_one, this::add), Ui.wide(this, 0));
        LinearLayout root = Ui.column(this);
        root.setFitsSystemWindows(true);
        root.addView(header);
        root.addView(scroll, new LinearLayout.LayoutParams(-1, 0, 1));
        root.addView(foot);
        setContentView(root);
        header.say(server.name());
    }

    private void add() {
        new Sheet(this).head(R.string.cloud_add_one)
                .choice(R.drawable.cloud, "kDrive", getString(R.string.cloud_kdrive_about), false, () -> startActivity(new Intent(this, CloudActivity.class)))
                .choice(R.drawable.cloud, "WebDAV", getString(R.string.cloud_dav_about), false, () -> startActivity(new Intent(this, CloudActivity.class).putExtra("kind", CloudActivity.WEBDAV)))
                .show();
    }

    @Override
    protected void onStart() {
        super.onStart();
        look();
    }

    private void look() {
        if (content.getChildCount() == 0) {
            note(getString(R.string.loading));
        }
        server.<JSONObject>call("clouds", new JSONObject(), answer -> show(answer.optJSONArray("clouds")), error -> {
            content.removeAllViews();
            note(error);
        });
    }

    private void note(String text) {
        TextView note = Ui.text(this, text, 15, R.attr.look_muted, 400);
        note.setPadding(Ui.dp(this, 4), Ui.dp(this, 10), Ui.dp(this, 4), Ui.dp(this, 10));
        content.addView(note);
    }

    private void show(JSONArray clouds) {
        if (isDestroyed()) {
            return;
        }
        content.removeAllViews();

        if (clouds == null || clouds.length() == 0) {
            note(getString(R.string.clouds_none));

            return;
        }
        LinearLayout card = Ui.card(this);

        for (int i = 0; i < clouds.length(); i++) {
            JSONObject cloud = clouds.optJSONObject(i);
            String error = cloud.optString("error");
            Ui.Row row = fill(new Ui.Row(this), cloud.optString("name"), cloud.optLong("used"), cloud.optLong("total"), error, 76); // room for the dots

            if (!error.isEmpty()) {
                row.end(null);
            }
            card.addView(row.tap(error.isEmpty() ? () -> open(cloud) : () -> menu(cloud)).menu(() -> menu(cloud)));
        }
        content.addView(card, Ui.wide(this, 12));
    }

    /** The line of a cloud, here and in Files. */
    static Ui.Row fill(Ui.Row row, String name, long used, long total, String error) {
        return fill(row, name, used, total, error, 104);
    }

    private static Ui.Row fill(Ui.Row row, String name, long used, long total, String error, int gauge) {
        if (error.isEmpty() && total > 0) {
            Disk.fill(row, name, "", used, total, gauge);
            row.icon.setImageResource(R.drawable.cloud);
        } else {
            row.fill(R.drawable.cloud, name, error).end(Ui.chevron(row.getContext()));
            row.detail.setTextColor(Look.color(row.getContext(), R.attr.look_warn));
        }

        return row;
    }

    private void open(JSONObject cloud) {
        FilesActivity.open(this, server.folder(RemoteFile.CLOUD + cloud.optString("name"), ""));
    }

    private void menu(JSONObject cloud) {
        String name = cloud.optString("name");
        boolean dav = cloud.optString("kind").equals(CloudActivity.WEBDAV);
        new Sheet(this).head(R.drawable.cloud, name, cloud.optString("about"))
                .item(R.drawable.folder, R.string.cloud_open, () -> open(cloud))
                .item(R.drawable.key, dav ? R.string.cloud_new_password : R.string.cloud_new_token, () -> startActivity(new Intent(this, CloudActivity.class).putExtra("name", name)
                        .putExtra("drive", cloud.optLong("drive")).putExtra("kind", cloud.optString("kind")).putExtra("cloud", cloud.optString("id"))))
                .item(R.drawable.trash, R.string.cloud_remove, () -> Sheet.confirm(this, getString(R.string.cloud_remove), getString(R.string.cloud_remove_sure, name),
                        R.string.friend_remove_yes, () -> remove(cloud.optString("id"), name)))
                .show();
    }

    private void remove(String id, String name) {
        try {
            server.call("cloudremove", new JSONObject().put("cloud", id), done -> {
                if (server.lastFolder().root().equals(RemoteFile.CLOUD + name)) { // the next download has to go somewhere else
                    server.setLastFolder(server.folder("", ""));
                }
                look();
            }, error -> Toast.makeText(this, error, Toast.LENGTH_LONG).show());
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
    }
}
