package io.github.zinosaure.portolan;

import android.content.Context;
import android.graphics.Bitmap;
import android.net.Uri;
import android.os.Bundle;
import android.text.Editable;
import android.text.TextWatcher;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.view.inputmethod.InputMethodManager;
import android.widget.BaseAdapter;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.ListView;
import android.widget.TextView;

import java.util.List;
import java.util.Locale;
import java.util.stream.Collectors;

/** A list of the browser, each entry on its card: tabs, bookmarks, history. One can search in it. */
abstract class ListScreen extends BaseActivity {
    /** At its end is a cross, or three dots when there is a menu. */
    record Entry(int icon, Bitmap picture, String title, String url, boolean current, Runnable open, Runnable remove, Runnable menu) {
        /** The name of a folder, above what is in it. */
        static Entry heading(String name) {
            return new Entry(0, null, name, null, false, null, null, null);
        }
    }

    LinearLayout root;
    private FrameLayout top;
    private LinearLayout searching;
    private EditText sought;
    private TextView nothing;
    private ListView list;
    private boolean placed; // at the current entry, once
    private List<Entry> entries = List.of();
    private BaseAdapter adapter;

    abstract List<Entry> load();

    /** What stands at the top while one is not searching. */
    abstract View top();

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        adapter = new BaseAdapter() {
            @Override
            public int getCount() {
                return entries.size();
            }

            @Override
            public Object getItem(int i) {
                return entries.get(i);
            }

            @Override
            public long getItemId(int i) {
                return i;
            }

            @Override
            public int getViewTypeCount() {
                return 2;
            }

            @Override
            public int getItemViewType(int i) {
                return entries.get(i).url == null ? 1 : 0;
            }

            @Override
            public View getView(int i, View reused, ViewGroup parent) {
                Entry entry = entries.get(i);

                if (entry.url == null) {
                    TextView heading = Ui.text(ListScreen.this, entry.title, 13.5f, R.attr.look_accent, 700);
                    heading.setAccessibilityHeading(true);
                    heading.setPadding(Ui.dp(ListScreen.this, 20), Ui.dp(ListScreen.this, 14), Ui.dp(ListScreen.this, 20), Ui.dp(ListScreen.this, 4));

                    return heading;
                }
                Ui.Item item = reused instanceof Ui.Item again ? again : new Ui.Item(ListScreen.this);
                String host = Uri.parse(entry.url).getHost();
                item.fill(entry.icon, entry.picture, entry.title.isEmpty() ? entry.url : entry.title, host == null ? "" : host.replaceFirst("^www\\.", ""),
                        entry.current, entry.open);

                if (entry.menu != null) {
                    item.end(R.drawable.more, R.string.favourite_menu, entry.menu);
                } else {
                    item.end(R.drawable.close, R.string.remove, () -> {
                        entry.remove.run();
                        refresh();
                    });
                }
                item.detail.setContentDescription(entry.url);

                return item;
            }
        };
        list = new ListView(this);
        list.setAdapter(adapter);
        list.setDivider(null);
        list.setSelector(android.R.color.transparent);
        list.setClipToPadding(false);
        list.setPadding(0, Ui.dp(this, 4), 0, Ui.dp(this, 8));
        nothing = Ui.text(this, getString(R.string.nothing_here), 15, R.attr.look_muted, 400);
        nothing.setGravity(Gravity.CENTER);
        FrameLayout middle = new FrameLayout(this);
        middle.addView(list);
        middle.addView(nothing);

        sought = Ui.field(this, "", getString(R.string.search));
        sought.setTextSize(15);
        sought.addTextChangedListener(new TextWatcher() {
            @Override
            public void beforeTextChanged(CharSequence text, int start, int count, int after) {
            }

            @Override
            public void onTextChanged(CharSequence text, int start, int before, int count) {
            }

            @Override
            public void afterTextChanged(Editable text) {
                refresh();
            }
        });
        searching = Ui.line(this);
        searching.setPadding(Ui.dp(this, 16), Ui.dp(this, 8), Ui.dp(this, 6), Ui.dp(this, 6));
        searching.addView(sought, new LinearLayout.LayoutParams(0, -2, 1));
        searching.addView(Ui.button(this, R.drawable.close, R.string.close, view -> search(false)));

        top = new FrameLayout(this);
        root = Ui.column(this);
        root.setFitsSystemWindows(true);
        root.addView(top);
        root.addView(middle, new LinearLayout.LayoutParams(-1, 0, 1));
        setContentView(root);
    }

    void search(boolean on) {
        top.removeAllViews();
        top.addView(on ? searching : top());
        InputMethodManager keyboard = getSystemService(InputMethodManager.class);

        if (on) {
            sought.requestFocus();
            keyboard.showSoftInput(sought, 0);
        } else {
            keyboard.hideSoftInputFromWindow(sought.getWindowToken(), 0);
            sought.setText("");
        }
    }

    @Override
    public void onBackPressed() {
        if (searching.getParent() != null) {
            search(false);
        } else {
            super.onBackPressed();
        }
    }

    @Override
    protected void onResume() {
        super.onResume();
        refresh();
    }

    void refresh() {
        String text = sought.getText().toString().trim().toLowerCase(Locale.ROOT);
        entries = load().stream().filter(entry -> text.isEmpty() || entry.url != null && (entry.title + " " + entry.url).toLowerCase(Locale.ROOT).contains(text))
                .collect(Collectors.toList());
        nothing.setVisibility(entries.isEmpty() ? View.VISIBLE : View.GONE);
        adapter.notifyDataSetChanged();

        if (!placed) {
            placed = true;

            for (int i = 1; i < entries.size(); i++) {
                if (entries.get(i).current) {
                    list.setSelection(i - 1);
                }
            }
        }

        if (searching.getParent() == null) {
            top.removeAllViews();
            top.addView(top());
        }
    }

    /** A line of the suggestions under the address. */
    static Ui.Row row(Context context, View reused, int icon, String title, String detail) {
        Ui.Row row = reused instanceof Ui.Row again ? again : new Ui.Row(context);

        return row.fill(icon, title.isEmpty() ? detail : title, detail);
    }
}
