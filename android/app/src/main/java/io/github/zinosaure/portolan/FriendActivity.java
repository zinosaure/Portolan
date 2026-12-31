package io.github.zinosaure.portolan;

import android.content.Intent;
import android.net.Uri;
import android.os.Bundle;
import android.text.Editable;
import android.text.InputType;
import android.text.TextWatcher;
import android.view.Gravity;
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

import java.util.ArrayList;
import java.util.List;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/** What one shares with a friend, chosen when inviting, when joining, and at any time after. See server/friends.go. */
public final class FriendActivity extends BaseActivity {
    private static final Pattern ADDRESS = Pattern.compile("https?://[^\\s,;]+[^\\s,;.]"), CODE = Pattern.compile("(?<!\\d)(\\d{3}) ?(\\d{3})(?!\\d)");

    private Server server;
    private String what; // invite, join or edit
    private JSONObject friend; // edit only
    private EditText address, code;
    private LinearLayout folders;
    private TextView problem, go;
    private boolean busy;
    private final List<JSONObject> gives = new ArrayList<>();

    /** What a right is called. */
    static int right(String right) {
        return switch (right) {
            case "add" -> R.string.friend_add;
            case "change" -> R.string.friend_change;
            default -> R.string.friend_read;
        };
    }

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        server = new Server(this);
        what = getIntent().hasExtra("what") ? getIntent().getStringExtra("what") : "join";

        if (!server.paired()) {
            Toast.makeText(this, R.string.friend_no_server, Toast.LENGTH_LONG).show();
            Pairing.open(this, null);
            finish();

            return;
        }

        try {
            friend = what.equals("edit") ? new JSONObject(getIntent().getStringExtra("friend")) : null;
            JSONArray given = state != null ? new JSONArray(state.getString("gives")) : friend == null ? new JSONArray() : friend.optJSONArray("gives");

            for (int i = 0; given != null && i < given.length(); i++) {
                gives.add(given.getJSONObject(i));
            }
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
        LinearLayout form = Ui.column(this);
        form.setPadding(Ui.dp(this, 20), Ui.dp(this, 4), Ui.dp(this, 20), Ui.dp(this, 24));

        if (what.equals("join")) {
            form.addView(Ui.text(this, getString(R.string.friend_join_how), 15, R.attr.look_muted, 400));
            address = field(form, R.string.friend_address, 0, "https://portolan.example.com");
            code = field(form, R.string.friend_code, 0, "123 456");
            code.setInputType(InputType.TYPE_CLASS_PHONE); // digits
            code.setTextSize(26);
            code.setLetterSpacing(0.08f);
            code.setGravity(Gravity.CENTER);
            address.addTextChangedListener(new TextWatcher() {
                private boolean pasted;

                @Override
                public void beforeTextChanged(CharSequence text, int start, int count, int after) {
                }

                @Override
                public void onTextChanged(CharSequence text, int start, int before, int count) {
                    pasted = count > 20; // at once
                }

                @Override
                public void afterTextChanged(Editable text) {
                    String[] found = pasted ? sorted(text.toString()) : null;

                    if (found != null) {
                        pasted = false;
                        code.setText(found[1]);
                        address.setText(found[0]);
                    }
                }
            });
        }
        title(form, R.string.friend_gives);
        form.addView(Ui.text(this, getString(R.string.friend_gives_about), 13.5f, R.attr.look_muted, 400));
        folders = Ui.column(this);
        form.addView(folders, Ui.wide(this, 8));
        form.addView(Ui.secondary(this, R.string.friend_add_folder, this::add), Ui.wide(this, 4));

        if (what.equals("edit")) {
            address = field(form, R.string.friend_address, R.string.friend_address_about, "");
            address.setText(friend.optString("address"));
        }
        problem = Ui.text(this, "", 14.5f, R.attr.look_warn, 600);
        problem.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        problem.setVisibility(View.GONE);
        form.addView(problem, Ui.wide(this, 14));
        go = Ui.primary(this, action(), this::go);
        form.addView(go, Ui.wide(this, 16));

        ScrollView scroll = new ScrollView(this);
        scroll.setFillViewport(true);
        scroll.addView(form);
        LinearLayout root = Ui.column(this);
        root.setFitsSystemWindows(true);
        Ui.Header header = new Ui.Header(this, friend != null ? friend.optString("name") : getString(what.equals("invite") ? R.string.friend_invite : R.string.friend_invited));
        root.addView(header);
        root.addView(scroll, new LinearLayout.LayoutParams(-1, 0, 1));
        setContentView(root);
        header.say(server.name());
        getWindow().setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE | WindowManager.LayoutParams.SOFT_INPUT_STATE_HIDDEN);
        fill();

        if (state == null) {
            link(getIntent());
        }
    }

    @Override
    protected void onSaveInstanceState(Bundle state) {
        super.onSaveInstanceState(state);
        state.putString("gives", new JSONArray(gives).toString());
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        link(intent);
    }

    /** Nothing is sent before the person has seen where. */
    private void link(Intent intent) {
        Uri link = intent.getData();

        if (code == null || link == null || !Pairing.SCHEME.equals(link.getScheme())) {
            return;
        }
        address.setText(link.getQueryParameter("address"));
        code.setText(link.getQueryParameter("code"));
    }

    /** The address and the code in the message of a friend, or null when it is not one. */
    static String[] sorted(String text) {
        Matcher place = ADDRESS.matcher(text);

        if (!place.find()) {
            return null;
        }
        Matcher digits = CODE.matcher(text.replace(place.group(), " ")); // an address has digits too

        return digits.find() ? new String[]{place.group(), digits.group(1) + " " + digits.group(2)} : null;
    }

    private int action() {
        return what.equals("invite") ? R.string.friend_create : what.equals("join") ? R.string.friend_join : R.string.ok;
    }

    private void title(LinearLayout form, int name) {
        TextView title = Ui.text(this, getString(name), 15, R.attr.look_text, 600);
        title.setAccessibilityHeading(true);
        form.addView(title, Ui.wide(this, 18));
    }

    private EditText field(LinearLayout form, int name, int about, String example) {
        title(form, name);

        if (about != 0) {
            form.addView(Ui.text(this, getString(about), 13.5f, R.attr.look_muted, 400));
        }
        EditText field = Ui.field(this, "", example);
        field.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        field.setContentDescription(getString(name));
        form.addView(field, Ui.wide(this, 8));

        return field;
    }

    // The folders

    private void fill() {
        folders.removeAllViews();

        if (gives.isEmpty()) {
            folders.addView(Ui.text(this, getString(R.string.friend_gives_nothing), 14.5f, R.attr.look_text, 500));

            return;
        }
        LinearLayout card = Ui.card(this);

        for (JSONObject one : gives) {
            Server.Folder folder = server.folder(one.optString("root"), one.optString("dir"));
            card.addView(new Ui.Row(this).fill(R.drawable.folder, folder.place(this), getString(right(one.optString("right")))).end(Ui.chevron(this)).tap(() -> ask(one)));
        }
        folders.addView(card);
    }

    private void add() {
        new FolderPicker(this, server, folder -> {
            try {
                JSONObject one = folder.json().put("right", "read");
                gives.removeIf(other -> other.optString("root").equals(folder.root()) && other.optString("dir").equals(folder.dir()));
                gives.add(one);
                fill();
                ask(one); // to read only is what it is until something else is chosen
            } catch (JSONException e) {
                throw new IllegalStateException(e);
            }
        }).anywhere().asking(R.string.friend_add_folder).showRoots();
    }

    private void ask(JSONObject one) {
        Sheet sheet = new Sheet(this).head(R.drawable.folder, server.folder(one.optString("root"), one.optString("dir")).place(this), getString(R.string.friend_right));
        choice(sheet, one, "read", R.string.friend_read_about);
        choice(sheet, one, "add", R.string.friend_add_about);
        choice(sheet, one, "change", R.string.friend_change_about);
        sheet.line();
        sheet.item(R.drawable.close, R.string.friend_not_shared, () -> {
            gives.remove(one);
            fill();
        });
        sheet.show();
    }

    private void choice(Sheet sheet, JSONObject one, String right, int about) {
        int icon = right.equals("read") ? R.drawable.open : right.equals("add") ? R.drawable.upload : R.drawable.edit;
        sheet.choice(icon, getString(right(right)), getString(about), one.optString("right").equals(right), () -> {
            try {
                one.put("right", right);
            } catch (JSONException e) {
                throw new IllegalStateException(e);
            }
            fill();
        });
    }

    // Sending

    private void say(String text) {
        problem.setText(text);
        problem.setVisibility(text.isEmpty() ? View.GONE : View.VISIBLE);
    }

    private void wait(boolean busy) {
        this.busy = busy;
        say("");
        go.setText(busy ? R.string.friend_joining : action());
        go.setAlpha(busy ? 0.6f : 1);
    }

    private void go() {
        if (busy) {
            return;
        }
        JSONObject request = new JSONObject();

        try {
            request.put("gives", new JSONArray(gives));

            if (address != null) {
                request.put("address", address.getText().toString().trim());
            }

            if (what.equals("join")) {
                String digits = code.getText().toString().replaceAll("\\D", "");

                if (digits.length() != 6 || address.getText().toString().trim().isEmpty()) {
                    say(getString(R.string.friend_need));

                    return;
                }
                request.put("code", digits);
            }

            if (friend != null) {
                request.put("friend", friend.optString("id"));
            }
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
        wait(true);
        server.<JSONObject>call(what.equals("edit") ? "friend" : what, request, answer -> {
            if (what.equals("join")) {
                Toast.makeText(getApplicationContext(), getString(R.string.friend_joined, answer.optString("name")), Toast.LENGTH_LONG).show();
            }

            if (getIntent().getData() != null && !isDestroyed()) { // from a link: the list is not behind
                startActivity(new Intent(this, FriendsActivity.class));
            }
            finish();
        }, error -> {
            if (!isDestroyed()) {
                wait(false);
                say(error);
            }
        });
    }
}
