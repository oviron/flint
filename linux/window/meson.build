# The window of Flint on Linux: GTK 4 and libadwaita, written in Vala. The
# host, flint, starts it with the socket of its agent; it draws what the agent
# sends, sends what the person does, and exits when it is closed.
#
# The baseline is what Ubuntu 24.04 carries: Vala 0.56, GTK 4.14,
# libadwaita 1.5. Newer API is not used.
project('flint-window', 'vala', 'c',
  version: '0.0.0',
  meson_version: '>= 1.3.0',
  default_options: ['buildtype=release', 'warning_level=1'],
)

gnome = import('gnome')

deps = [
  dependency('glib-2.0', version: '>= 2.80'),
  dependency('gio-2.0'),
  dependency('gio-unix-2.0'),
  dependency('gtk4', version: '>= 4.14'),
  dependency('libadwaita-1', version: '>= 1.5'),
  dependency('json-glib-1.0', version: '>= 1.8'),
]

vala_args = [
  '--target-glib=2.80',
  '--vapidir', meson.current_source_dir() / 'vapi',
  '--pkg=posix',
]

# QR codes: drawing a server as a code and reading codes from pictures.
# They take two more system libraries, libqrencode and zbar;
# -Dqr=disabled builds without them.
qrencode = dependency('libqrencode', required: get_option('qr'))
zbar = dependency('zbar', required: get_option('qr'))
if qrencode.found() and zbar.found()
  deps += [qrencode, zbar]
  vala_args += ['--define=QR', '--pkg=libqrencode', '--pkg=zbar']
endif

# The strings are those of every Flint app, read from l10n as they are.
resources = gnome.compile_resources('resources',
  'data/flint-window.gresource.xml',
  source_dir: ['data', '../data/icons', '../../l10n'],
  c_name: 'flint_window',
)

sources = files(
  'src/main.vala',
  'src/agent.vala',
  'src/types.vala',
  'src/l10n.vala',
  'src/format.vala',
  'src/ui.vala',
  'src/prefs.vala',
  'src/page.vala',
  'src/window.vala',
  'src/header.vala',
  'src/qr.vala',
)

# Each page keeps to its own files, so pages can be worked on side by side.
sources += files(
  'src/servers/page.vala',
  'src/servers/rows.vala',
  'src/servers/importing.vala',
  'src/servers/subscriptions.vala',
)
sources += files('src/pages/routing.vala', 'src/pages/routing_editor.vala')
sources += files('src/pages/connections.vala')
sources += files('src/pages/log.vala')
sources += files('src/pages/settings.vala', 'src/pages/cores.vala')
sources += files('src/telemetry.vala')

executable('flint-window', sources, resources,
  dependencies: deps,
  vala_args: vala_args,
  # The C that valac writes is not ours to warn about.
  c_args: ['-w'],
  link_args: ['-lm'],
  install: true,
  install_dir: get_option('libdir') / 'flint',
)
