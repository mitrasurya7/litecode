//go:build linux && cgo && webkit2_41

package main

/*
#cgo pkg-config: gtk+-3.0 webkit2gtk-4.1
#include <gtk/gtk.h>
#include <gdk/gdkkeysyms.h>
#include <webkit2/webkit2.h>

static GtkWidget* find_webview(GtkWidget *w) {
    if (!w) return NULL;
    if (WEBKIT_IS_WEB_VIEW(w)) return w;
    if (GTK_IS_CONTAINER(w)) {
        GList *children = gtk_container_get_children(GTK_CONTAINER(w));
        for (GList *l = children; l != NULL; l = l->next) {
            GtkWidget *found = find_webview(GTK_WIDGET(l->data));
            if (found) {
                g_list_free(children);
                return found;
            }
        }
        g_list_free(children);
    }
    return NULL;
}

static void adjust_zoom(WebKitWebView *wv, double delta, gboolean reset) {
    double z = reset ? 1.0 : webkit_web_view_get_zoom_level(wv) + delta;
    if (z < 0.5) z = 0.5;
    if (z > 3.0) z = 3.0;
    webkit_web_view_set_zoom_level(wv, z);
}

static gboolean on_zoom_key_press(GtkWidget *widget, GdkEventKey *event, gpointer user_data) {
    (void)widget;
    WebKitWebView *wv = WEBKIT_WEB_VIEW(user_data);
    guint mods = event->state & gtk_accelerator_get_default_mod_mask();
    if (!(mods & GDK_CONTROL_MASK) || (mods & GDK_MOD1_MASK)) {
        return FALSE;
    }
    switch (event->keyval) {
    case GDK_KEY_plus:
    case GDK_KEY_equal:
    case GDK_KEY_KP_Add:
        adjust_zoom(wv, 0.1, FALSE);
        return TRUE;
    case GDK_KEY_minus:
    case GDK_KEY_underscore:
    case GDK_KEY_KP_Subtract:
        adjust_zoom(wv, -0.1, FALSE);
        return TRUE;
    case GDK_KEY_0:
    case GDK_KEY_KP_0:
        if (!(mods & GDK_SHIFT_MASK)) {
            adjust_zoom(wv, 0.0, TRUE);
            return TRUE;
        }
        break;
    }
    return FALSE;
}

static gboolean on_zoom_scroll(GtkWidget *widget, GdkEventScroll *event, gpointer user_data) {
    (void)widget;
    WebKitWebView *wv = WEBKIT_WEB_VIEW(user_data);
    guint mods = event->state & gtk_accelerator_get_default_mod_mask();
    if (mods != GDK_CONTROL_MASK) {
        return FALSE;
    }
    if (event->direction == GDK_SCROLL_UP) {
        adjust_zoom(wv, 0.1, FALSE);
        return TRUE;
    }
    if (event->direction == GDK_SCROLL_DOWN) {
        adjust_zoom(wv, -0.1, FALSE);
        return TRUE;
    }
    if (event->direction == GDK_SCROLL_SMOOTH) {
        gdouble dx = 0, dy = 0;
        if (gdk_event_get_scroll_deltas((GdkEvent *)event, &dx, &dy) && dy != 0) {
            adjust_zoom(wv, dy < 0 ? 0.1 : -0.1, FALSE);
            return TRUE;
        }
    }
    return FALSE;
}

static gboolean install_zoom_idle(gpointer user_data) {
    (void)user_data;
    GList *toplevels = gtk_window_list_toplevels();
    for (GList *l = toplevels; l != NULL; l = l->next) {
        GtkWidget *win = GTK_WIDGET(l->data);
        if (g_object_get_data(G_OBJECT(win), "litecode-zoom-installed")) {
            continue;
        }
        GtkWidget *wv = find_webview(win);
        if (wv) {
            g_object_set_data(G_OBJECT(win), "litecode-zoom-installed", GINT_TO_POINTER(1));
            g_signal_connect(win, "key-press-event", G_CALLBACK(on_zoom_key_press), wv);
            g_signal_connect(wv, "scroll-event", G_CALLBACK(on_zoom_scroll), wv);
        }
    }
    g_list_free(toplevels);
    return G_SOURCE_REMOVE;
}

static void schedule_install_zoom(void) {
    g_idle_add(install_zoom_idle, NULL);
}
*/
import "C"

func enableWebViewZoom() {
	C.schedule_install_zoom()
}
