package io.github.zinosaure.portolan;

import android.content.Context;
import android.content.Intent;
import android.net.Uri;
import android.os.Bundle;
import android.text.InputFilter;
import android.text.InputType;
import android.view.Gravity;
import android.view.View;
import android.view.WindowManager;
import android.view.inputmethod.EditorInfo;
import android.view.inputmethod.InputMethodManager;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;

/** One server more: where it is, at home or from outside, and the code it shows. */
public final class PairActivity extends BaseActivity {
    private static final String SECURE = "https://";

    private EditText local, global, code;
    private TextView problem, pair;
    private boolean busy;

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        LinearLayout form = Ui.column(this);
        form.setPadding(Ui.dp(this, 20), Ui.dp(this, 4), Ui.dp(this, 20), Ui.dp(this, 24));
        form.addView(Ui.text(this, getString(R.string.pair_how), 15, R.attr.look_muted, 400));
        local = field(form, R.string.local_address, R.string.local_about, "192.168.0.10:" + Pairing.PORT, InputType.TYPE_TEXT_VARIATION_URI);
        global = field(form, R.string.public_address, R.string.public_about, "https://portolan.example.com", InputType.TYPE_TEXT_VARIATION_URI);
        set(global, null);
        code = field(form, R.string.pair_code, R.string.pair_code_about, "123456", 0);
        code.setInputType(InputType.TYPE_CLASS_PHONE); // digits
        code.setFilters(new InputFilter[]{new InputFilter.LengthFilter(12)});
        code.setTextSize(26);
        code.setLetterSpacing(0.08f);
        code.setGravity(Gravity.CENTER);
        code.setImeOptions(EditorInfo.IME_ACTION_GO);
        code.setOnEditorActionListener((view, action, event) -> {
            pair();

            return true;
        });
        problem = Ui.text(this, "", 14.5f, R.attr.look_warn, 600);
        problem.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        problem.setVisibility(View.GONE);
        form.addView(problem, Ui.wide(this, 14));
        pair = Ui.primary(this, R.string.pair, this::pair);
        form.addView(pair, Ui.wide(this, 16));
        form.addView(Ui.secondary(this, R.string.scan_instead, () -> startActivity(new Intent(this, ScanActivity.class))), Ui.wide(this, 10));
        form.addView(Ui.text(this, getString(R.string.pair_trust), 13.5f, R.attr.look_muted, 400), Ui.wide(this, 18));

        ScrollView scroll = new ScrollView(this);
        scroll.setFillViewport(true);
        scroll.addView(form);
        LinearLayout root = Ui.column(this);
        root.setFitsSystemWindows(true);
        root.addView(new Ui.Header(this, getString(R.string.pair_title)));
        root.addView(scroll, new LinearLayout.LayoutParams(-1, 0, 1));
        setContentView(root);
        getWindow().setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE);

        if (state == null) {
            fill(getIntent());
        }
    }

    private EditText field(LinearLayout form, int name, int about, String example, int kind) {
        TextView label = Ui.text(this, getString(name), 15, R.attr.look_text, 600);
        form.addView(label, Ui.wide(this, 18));
        form.addView(Ui.text(this, getString(about), 13.5f, R.attr.look_muted, 400));
        EditText field = Ui.field(this, "", example);
        field.setId(View.generateViewId());
        label.setLabelFor(field.getId());
        field.setInputType(InputType.TYPE_CLASS_TEXT | kind);
        form.addView(field, Ui.wide(this, 8));

        return field;
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        fill(intent);
    }

    /** From a scanned code, or a link. Nothing is sent before the person has seen where. */
    private void fill(Intent intent) {
        Uri link = intent.getData();

        if (link == null || !Pairing.SCHEME.equals(link.getScheme())) {
            return;
        }
        set(local, link.getQueryParameter("local"));
        set(global, link.getQueryParameter("public"));
        set(code, link.getQueryParameter("code"));
        say("");
    }

    /** A public address always begins the same way: that much is written already. */
    private void set(EditText field, String text) {
        field.setText(text != null && !text.isEmpty() ? text : field == global ? SECURE : "");
        field.setSelection(field.length());
    }

    private void say(String text) {
        problem.setText(text);
        problem.setVisibility(text.isEmpty() ? View.GONE : View.VISIBLE);
    }

    private void pair() {
        String near = Pairing.address(local.getText().toString(), true), far = Pairing.address(global.getText().toString(), false);
        String digits = code.getText().toString().replaceAll("\\D", "");

        if (busy) {
            return;
        }

        if (near == null || far == null) {
            say(getString(R.string.pair_bad_address, getString(near == null ? R.string.local_address : R.string.public_address)));

            return;
        }

        if (near.isEmpty() && far.isEmpty()) {
            say(getString(R.string.pair_no_address));

            return;
        }

        if (digits.length() != 6) {
            say(getString(R.string.pair_six));

            return;
        }
        wait(true);
        getSystemService(InputMethodManager.class).hideSoftInputFromWindow(code.getWindowToken(), 0);
        Context app = getApplicationContext();
        Pairing.start(app, near, far, digits, server -> {
            Toast.makeText(app, app.getString(R.string.paired_with, server.name()), Toast.LENGTH_LONG).show();
            HomeActivity.anew(this);
        }, error -> {
            if (!isDestroyed()) {
                wait(false);
                say(error);
            }
        });
    }

    private void wait(boolean busy) {
        this.busy = busy;
        say("");
        pair.setText(busy ? R.string.pairing : R.string.pair);
        pair.setAlpha(busy ? 0.6f : 1);
    }
}
