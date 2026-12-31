package io.github.zinosaure.portolan;

import android.content.Intent;
import android.net.Uri;
import android.os.Bundle;
import android.text.InputType;
import android.text.format.Formatter;
import android.view.View;
import android.view.WindowManager;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/**
 * Opens a cloud to the server: a kDrive, with a token that its owner makes at Infomaniak, or one that speaks WebDAV, with a name and a password.
 * The token or the password goes to the server, and never comes back.
 */
public final class CloudActivity extends BaseActivity {
    private static final String TOKENS = "https://manager.infomaniak.com/v3/ng/profile/user/token/list";

    static final String WEBDAV = "webdav";

    private Server server;
    private boolean dav;
    private EditText address, user; // of WebDAV
    private EditText token, number;
    private LinearLayout asked; // for the number, when the token does not say which drives it opens
    private TextView problem, go;
    private long drive; // known when only the token is new
    private boolean busy;

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        server = new Server(this);
        drive = getIntent().getLongExtra("drive", 0);
        dav = WEBDAV.equals(getIntent().getStringExtra("kind"));
        String known = getIntent().getStringExtra("cloud"); // only its token is new
        LinearLayout form = Ui.column(this);
        form.setPadding(Ui.dp(this, 20), Ui.dp(this, 4), Ui.dp(this, 20), Ui.dp(this, 24));
        form.addView(Ui.text(this, getString(dav ? R.string.cloud_dav_how : R.string.cloud_how), 15, R.attr.look_muted, 400));

        if (dav && known == null) {
            address = field(form, R.string.cloud_address, R.string.cloud_address_about);
            address.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
            user = field(form, R.string.cloud_user, 0);
            user.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        }
        LinearLayout steps = Ui.card(this);
        steps.setPadding(Ui.dp(this, 16), Ui.dp(this, 14), Ui.dp(this, 16), Ui.dp(this, 8));
        steps.addView(Ui.text(this, getString(R.string.cloud_steps), 15, R.attr.look_text, 500));
        steps.addView(Ui.secondary(this, R.string.cloud_tokens, () -> startActivity(new Intent(Intent.ACTION_VIEW, Uri.parse(TOKENS), this, MainActivity.class))), Ui.wide(this, 6));

        if (!dav) {
            form.addView(steps, Ui.wide(this, 14));
        }
        token = field(form, dav ? R.string.cloud_password : R.string.cloud_token, dav ? R.string.cloud_password_about : 0);
        token.setInputType(InputType.TYPE_CLASS_TEXT | (dav ? InputType.TYPE_TEXT_VARIATION_PASSWORD : InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD) | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS); // not learnt by the keyboard
        asked = Ui.column(this);
        asked.setVisibility(View.GONE);
        number = field(asked, R.string.cloud_number, R.string.cloud_number_about);
        number.setInputType(InputType.TYPE_CLASS_NUMBER);
        form.addView(asked);

        problem = Ui.text(this, "", 14.5f, R.attr.look_warn, 600);
        problem.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        problem.setVisibility(View.GONE);
        form.addView(problem, Ui.wide(this, 14));
        go = Ui.primary(this, R.string.cloud_continue, this::go);
        form.addView(go, Ui.wide(this, 16));

        ScrollView scroll = new ScrollView(this);
        scroll.setFillViewport(true);
        scroll.addView(form);
        LinearLayout root = Ui.column(this);
        root.setFitsSystemWindows(true);
        Ui.Header header = new Ui.Header(this, known == null ? getString(dav ? R.string.cloud_add_dav : R.string.cloud_add) : getIntent().getStringExtra("name"));
        root.addView(header);
        root.addView(scroll, new LinearLayout.LayoutParams(-1, 0, 1));
        setContentView(root);
        header.say(server.name());
        getWindow().setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE | WindowManager.LayoutParams.SOFT_INPUT_STATE_HIDDEN);
    }

    private EditText field(LinearLayout form, int name, int about) {
        TextView title = Ui.text(this, getString(name), 15, R.attr.look_text, 600);
        title.setAccessibilityHeading(true);
        form.addView(title, Ui.wide(this, 18));

        if (about != 0) {
            form.addView(Ui.text(this, getString(about), 13.5f, R.attr.look_muted, 400));
        }
        EditText field = Ui.field(this, "", "");
        field.setContentDescription(getString(name));
        form.addView(field, Ui.wide(this, 8));

        return field;
    }

    private void wait(boolean waits, String text) {
        busy = waits;
        go.setText(waits ? R.string.friend_joining : R.string.cloud_continue);
        go.setAlpha(waits ? 0.6f : 1);
        problem.setText(text);
        problem.setVisibility(text.isEmpty() ? View.GONE : View.VISIBLE);
    }

    private void go() {
        if (busy) {
            return;
        }
        String typed = number.getText().toString().trim();

        if (dav) {
            if (address != null && address.getText().toString().isBlank()) {
                wait(false, getString(R.string.cloud_need_address));
            } else {
                add(0);
            }

            return;
        }

        if (token.getText().toString().isBlank()) {
            wait(false, getString(R.string.cloud_need_token));
        } else if (drive != 0) {
            add(drive);
        } else if (typed.length() > 0 && typed.length() < 19) {
            add(Long.parseLong(typed));
        } else {
            ask("cloudlook", 0, answer -> choose(answer.optJSONArray("drives")));
        }
    }

    private void ask(String op, long which, java.util.function.Consumer<JSONObject> then) {
        wait(true, "");

        try {
            String secret = token.getText().toString();
            JSONObject request = new JSONObject().put("token", dav ? secret : secret.trim()).put("drive", which);

            if (dav) {
                request.put("cloud", getIntent().getStringExtra("cloud")).put("address", address == null ? "" : address.getText().toString().trim())
                        .put("user", user == null ? "" : user.getText().toString().trim());
            }
            server.<JSONObject>call(op, request, answer -> {
                if (!isDestroyed()) {
                    wait(false, "");
                    then.accept(answer);
                }
            }, error -> {
                if (!isDestroyed()) {
                    wait(false, error);
                }
            });
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
    }

    private void choose(JSONArray drives) {
        if (drives == null || drives.length() == 0) {
            asked.setVisibility(View.VISIBLE);
            number.requestFocus();

            return;
        }

        if (drives.length() == 1) {
            add(drives.optJSONObject(0).optLong("id"));

            return;
        }
        Sheet sheet = new Sheet(this).head(R.string.cloud_which);

        for (int i = 0; i < drives.length(); i++) {
            JSONObject one = drives.optJSONObject(i);
            sheet.choice(R.drawable.cloud, one.optString("name"), Formatter.formatShortFileSize(this, one.optLong("size")), false, () -> add(one.optLong("id")));
        }
        sheet.show();
    }

    private void add(long which) {
        ask(dav ? "clouddav" : "cloudadd", which, answer -> { // apart: a server that does not know WebDAV would send the password to the company of the kDrive
            Toast.makeText(getApplicationContext(), getString(R.string.cloud_added, answer.optString("name")), Toast.LENGTH_LONG).show();
            finish();
        });
    }
}
