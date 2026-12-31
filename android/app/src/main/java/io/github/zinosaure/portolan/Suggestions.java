package io.github.zinosaure.portolan;

import android.content.Context;
import android.view.View;
import android.view.ViewGroup;
import android.widget.BaseAdapter;
import android.widget.Filter;
import android.widget.Filterable;

import java.util.List;

/** Known pages matching what is being typed. */
final class Suggestions extends BaseAdapter implements Filterable {
    private final Context context;
    private final Library library;
    private List<Library.Page> pages = List.of();

    Suggestions(Context context, Library library) {
        this.context = context;
        this.library = library;
    }

    @Override
    public int getCount() {
        return pages.size();
    }

    @Override
    public Library.Page getItem(int i) {
        return pages.get(i);
    }

    @Override
    public long getItemId(int i) {
        return i;
    }

    @Override
    public View getView(int i, View reused, ViewGroup parent) {
        return ListScreen.row(context, reused, R.drawable.globe, pages.get(i).title(), pages.get(i).url());
    }

    @Override
    public Filter getFilter() {
        return new Filter() {
            @Override
            protected FilterResults performFiltering(CharSequence typed) { // off the UI thread
                List<Library.Page> found = typed == null ? List.of() : library.search(typed.toString());
                FilterResults results = new FilterResults();
                results.values = found;
                results.count = found.size();

                return results;
            }

            @Override
            @SuppressWarnings("unchecked")
            protected void publishResults(CharSequence typed, FilterResults results) {
                pages = results.values == null ? List.of() : (List<Library.Page>) results.values;
                notifyDataSetChanged();
            }
        };
    }
}
