package io.github.zinosaure.portolan;

import android.content.Context;
import android.content.Intent;
import android.graphics.Typeface;
import android.os.Bundle;
import android.text.InputType;
import android.util.Log;
import android.view.Gravity;
import android.view.WindowManager;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;

import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;

/** Writes a command of the terminal, or changes one: see Commands. */
public final class CommandActivity extends BaseActivity {
    private static final int FILE = 1, MOST = 64 << 10;

    private Commands commands;
    private int place; // negative for a new one
    private EditText name, text;
    private LinearLayout ways;
    private boolean run;
    private Commands.Command first; // what is there when the screen opens

    /** A new one, which may have a text already. */
    static void add(Context context, Server server, String text) {
        context.startActivity(new Intent(context, CommandActivity.class).putExtra("server", server.id).putExtra("text", text));
    }

    static void edit(Context context, Server server, int place) {
        context.startActivity(new Intent(context, CommandActivity.class).putExtra("server", server.id).putExtra("place", place));
    }

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        commands = new Commands(this, getIntent().getStringExtra("server"));
        place = getIntent().getIntExtra("place", -1);
        first = place >= 0 ? commands.all().get(place) : new Commands.Command("", getIntent().hasExtra("text") ? getIntent().getStringExtra("text") : "", true);
        LinearLayout form = Ui.column(this);
        form.setPadding(Ui.dp(this, 20), Ui.dp(this, 4), Ui.dp(this, 20), Ui.dp(this, 24));
        name = field(form, R.string.command_name, state != null ? state.getString("name") : first.name());
        text = field(form, R.string.command_text, state != null ? state.getString("text") : first.text());
        text.setSingleLine(false);
        // As for a password that shows: no keyboard then corrects a command, nor learns it.
        text.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD | InputType.TYPE_TEXT_FLAG_MULTI_LINE | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
        text.setTypeface(Typeface.MONOSPACE);
        text.setTextSize(14.5f);
        text.setMinLines(5);
        text.setGravity(Gravity.TOP);
        form.addView(Ui.text(this, getString(R.string.command_about), 13.5f, R.attr.look_muted, 400), Ui.wide(this, 8));
        form.addView(Ui.secondary(this, R.string.command_file, () -> startActivityForResult(new Intent(Intent.ACTION_OPEN_DOCUMENT)
                .addCategory(Intent.CATEGORY_OPENABLE).setType("*/*"), FILE)), Ui.wide(this, 6));
        ways = Ui.card(this);
        form.addView(ways, Ui.wide(this, 14));
        choose(state != null ? state.getBoolean("run") : first.run());
        form.addView(Ui.primary(this, R.string.command_save, this::save), Ui.wide(this, 18));

        if (place >= 0) {
            form.addView(Ui.secondary(this, R.string.delete, () -> {
                commands.put(place, null);
                finish();
            }), Ui.wide(this, 6));
        }
        ScrollView scroll = new ScrollView(this);
        scroll.addView(form);
        LinearLayout root = Ui.column(this);
        root.setFitsSystemWindows(true);
        root.addView(new Ui.Header(this, getString(place < 0 ? R.string.command_new : R.string.command_edit)));
        root.addView(scroll, new LinearLayout.LayoutParams(-1, 0, 1));
        setContentView(root);
        getWindow().setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE | WindowManager.LayoutParams.SOFT_INPUT_STATE_HIDDEN);
    }

    private EditText field(LinearLayout form, int label, String value) {
        TextView title = Ui.text(this, getString(label), 15, R.attr.look_text, 600);
        title.setAccessibilityHeading(true);
        form.addView(title, Ui.wide(this, 14));
        EditText field = Ui.field(this, value, "");
        field.setContentDescription(getString(label));
        form.addView(field, Ui.wide(this, 8));

        return field;
    }

    private void choose(boolean runs) {
        run = runs;
        ways.removeAllViews();

        for (boolean one : new boolean[]{true, false}) {
            Ui.Row row = new Ui.Row(this).fill(one ? R.drawable.play : R.drawable.paste, getString(one ? R.string.command_runs : R.string.command_waits),
                    getString(one ? R.string.command_runs_about : R.string.command_waits_about)).tap(() -> choose(one));
            row.detail.setSingleLine(false);
            row.setSelected(one == run);

            if (one == run) {
                row.end(Ui.icon(this, R.drawable.check, R.attr.look_accent, 24));
            }
            row.setPadding(row.getPaddingLeft(), row.getPaddingTop(), Ui.dp(this, 16), row.getPaddingBottom());
            ways.addView(row);
        }
    }

    private Commands.Command written() {
        return new Commands.Command(name.getText().toString().trim(), TerminalView.clean(text.getText().toString()), run);
    }

    @Override
    protected void onSaveInstanceState(Bundle state) {
        super.onSaveInstanceState(state);
        state.putString("name", name.getText().toString());
        state.putString("text", text.getText().toString());
        state.putBoolean("run", run);
    }

    private void save() {
        Commands.Command one = written();

        if (one.start().isEmpty()) {
            Toast.makeText(this, R.string.command_empty, Toast.LENGTH_SHORT).show();

            return;
        }
        commands.put(place, one.name().isEmpty() ? new Commands.Command(one.start(), one.text(), run) : one);
        finish();
    }

    @Override
    protected void onActivityResult(int request, int outcome, Intent data) {
        super.onActivityResult(request, outcome, data);

        if (request != FILE || outcome != RESULT_OK || data == null || data.getData() == null) {
            return;
        }

        try (InputStream file = getContentResolver().openInputStream(data.getData())) {
            byte[] read = file.readNBytes(MOST + 1);
            String found = new String(read, StandardCharsets.UTF_8);

            if (read.length > MOST || found.indexOf('\0') >= 0) {
                Toast.makeText(this, R.string.command_not_text, Toast.LENGTH_LONG).show();

                return;
            }
            text.setText(found);
        } catch (IOException | SecurityException e) {
            Log.w("PortolanCommand", "not read", e);
            Toast.makeText(this, R.string.command_not_text, Toast.LENGTH_LONG).show();
        }
    }

    /** What was written is not lost by a slip of the finger. */
    @Override
    public void onBackPressed() {
        if (written().equals(first)) {
            super.onBackPressed();
        } else {
            Sheet.confirm(this, getString(R.string.command_leave), getString(R.string.command_leave_about), R.string.command_leave_yes, this::finish);
        }
    }
}
