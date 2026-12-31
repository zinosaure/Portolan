package io.github.zinosaure.portolan;

import android.content.Intent;
import android.os.Bundle;
import android.text.format.DateFormat;
import android.view.Gravity;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.time.OffsetDateTime;
import java.util.Date;

/** The friends of the current server, and the invitation that waits for one. */
public final class FriendsActivity extends BaseActivity {
    private Server server;
    private Ui.Header header;
    private LinearLayout content;

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        server = new Server(this);
        header = new Ui.Header(this, getString(R.string.friends));
        content = Ui.column(this);
        content.setPadding(Ui.dp(this, 16), 0, Ui.dp(this, 16), Ui.dp(this, 16));
        ScrollView scroll = new ScrollView(this);
        scroll.addView(content);
        LinearLayout foot = Ui.column(this);
        foot.setPadding(Ui.dp(this, 16), Ui.dp(this, 6), Ui.dp(this, 16), Ui.dp(this, 10));
        foot.addView(Ui.primary(this, R.string.friend_invite, () -> startActivity(new Intent(this, FriendActivity.class).putExtra("what", "invite"))), Ui.wide(this, 0));
        foot.addView(Ui.secondary(this, R.string.friend_invited, () -> startActivity(new Intent(this, FriendActivity.class))), Ui.wide(this, 4));
        LinearLayout root = Ui.column(this);
        root.setFitsSystemWindows(true);
        root.addView(header);
        root.addView(scroll, new LinearLayout.LayoutParams(-1, 0, 1));
        root.addView(foot);
        setContentView(root);
        header.say(server.name());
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
        server.<JSONObject>call("friends", new JSONObject(), this::show, error -> {
            content.removeAllViews();
            note(error);
        });
    }

    private void note(String text) {
        TextView note = Ui.text(this, text, 15, R.attr.look_muted, 400);
        note.setPadding(Ui.dp(this, 4), Ui.dp(this, 10), Ui.dp(this, 4), Ui.dp(this, 10));
        content.addView(note);
    }

    private void show(JSONObject answer) {
        if (isDestroyed()) {
            return;
        }
        content.removeAllViews();

        if (answer.has("invitation")) {
            showInvitation(answer.optJSONObject("invitation"));
        }
        JSONArray friends = answer.optJSONArray("friends");

        if (friends == null || friends.length() == 0) {
            note(getString(R.string.friends_none));

            return;
        }
        LinearLayout card = Ui.card(this);

        for (int i = 0; i < friends.length(); i++) {
            JSONObject friend = friends.optJSONObject(i);
            String how = friend.optBoolean("online") ? getString(R.string.friend_online) : friend.optString("error");
            Ui.Row row = new Ui.Row(this).fill(R.drawable.friends, friend.optString("name"), how).end(Ui.chevron(this)).tap(() -> menu(friend));
            row.detail.setSingleLine(false);

            if (!friend.optBoolean("online")) {
                row.detail.setTextColor(Look.color(this, R.attr.look_warn));
            }
            card.addView(row);
        }
        content.addView(card, Ui.wide(this, 12));
    }

    private void showInvitation(JSONObject invitation) {
        String code = invitation.optString("code"), address = invitation.optString("address"), digits = code.substring(0, 3) + " " + code.substring(3);
        String until = DateFormat.getTimeFormat(this).format(Date.from(OffsetDateTime.parse(invitation.optString("until")).toInstant()));
        LinearLayout card = Ui.card(this);
        card.setPadding(Ui.dp(this, 16), Ui.dp(this, 16), Ui.dp(this, 16), Ui.dp(this, 10));
        card.addView(Ui.text(this, getString(R.string.friend_waiting), 15, R.attr.look_accent, 700));
        TextView shown = Ui.title(this, digits, 34);
        shown.setGravity(Gravity.CENTER);
        shown.setTextIsSelectable(true);
        card.addView(shown, Ui.wide(this, 8));

        for (String line : new String[]{address, getString(R.string.friend_until, until)}) {
            TextView text = Ui.text(this, line, 14.5f, R.attr.look_muted, 500);
            text.setGravity(Gravity.CENTER);
            card.addView(text, Ui.wide(this, 2));
        }

        if (server.global().isEmpty()) {
            card.addView(Ui.text(this, getString(R.string.friend_no_address), 14, R.attr.look_warn, 500), Ui.wide(this, 10));
        }
        card.addView(Ui.primary(this, R.string.friend_send, () -> startActivity(Intent.createChooser(new Intent(Intent.ACTION_SEND).setType("text/plain")
                .putExtra(Intent.EXTRA_TEXT, getString(R.string.friend_message, address, digits, until)), null))), Ui.wide(this, 14));
        card.addView(Ui.secondary(this, R.string.friend_uninvite, () -> server.call("uninvite", new JSONObject(), done -> look(), this::toast)), Ui.wide(this, 2));
        content.addView(card, Ui.wide(this, 12));
    }

    private void menu(JSONObject friend) {
        String name = friend.optString("name");
        JSONArray offers = friend.optJSONArray("offers");
        Sheet sheet = new Sheet(this).head(R.drawable.friends, name, friend.optString("address").replaceFirst("^https?://", ""));
        sheet.section(R.string.friend_see);

        for (int i = 0; offers != null && i < offers.length(); i++) {
            JSONObject offer = offers.optJSONObject(i);
            sheet.choice(R.drawable.folder, offer.optString("name"), getString(FriendActivity.right(offer.optString("right"))), false,
                    () -> FilesActivity.open(this, server.folder("@" + name + "/" + offer.optString("name"), "")));
        }

        if (offers == null || offers.length() == 0) {
            sheet.text(getString(R.string.friend_nothing));
        }
        sheet.line();
        sheet.item(R.drawable.edit, R.string.friend_gives, () -> startActivity(new Intent(this, FriendActivity.class).putExtra("what", "edit").putExtra("friend", friend.toString())));
        sheet.item(R.drawable.trash, R.string.friend_remove, () -> Sheet.confirm(this, getString(R.string.friend_remove), getString(R.string.friend_remove_sure, name),
                R.string.friend_remove_yes, () -> remove(friend.optString("id"))));
        sheet.show();
    }

    private void remove(String id) {
        try {
            server.call("unfriend", new JSONObject().put("friend", id), done -> look(), this::toast);
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
    }

    private void toast(String text) {
        Toast.makeText(this, text, Toast.LENGTH_LONG).show();
    }
}
