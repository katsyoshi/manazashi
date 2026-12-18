# Rails context-size tasks for bench/context/run.sh.
# Pinned to rails/rails b6cb9ea7657ea46eb35fdd73b9b2174f7a93a8c0; line numbers
# below are valid only for that revision.

TASKS=(def_body refs find_file outline method_in_class def_body_ambiguous callers)

# Find ActiveRecord::Persistence#save and read its body. Both sides search
# activerecord/lib; the without side reads the file holding the intended hit.
def_body_target=activerecord/lib/active_record/persistence.rb
def_body_with() {
  step defs mz defs --path activerecord/lib save
  step show mz show --line 415 --context 20 activerecord/lib/active_record/persistence.rb
}
def_body_without() {
  step rg rg -n --sort path 'def save\b' activerecord/lib
  step read read_file activerecord/lib/active_record/persistence.rb
}

# List references of Hash#assert_valid_keys across the repository.
refs_target=activesupport/lib/active_support/core_ext/hash/keys.rb
refs_with() {
  step refs mz refs assert_valid_keys
}
refs_without() {
  step rg rg -n --sort path -w assert_valid_keys
}

# Locate the routing RouteSet implementation by file name.
find_file_target=actionpack/lib/action_dispatch/routing/route_set.rb
find_file_with() {
  step files mz files route_set
}
find_file_without() {
  step ls-files sh -c 'git ls-files | grep route_set'
}

# Understand what String inflection extensions exist.
outline_target=activesupport/lib/active_support/core_ext/string/inflections.rb
outline_with() {
  step outline mz outline activesupport/lib/active_support/core_ext/string/inflections.rb
}
outline_without() {
  step read read_file activesupport/lib/active_support/core_ext/string/inflections.rb
}

# Read ActionController::Metal#dispatch when the file is already known.
method_in_class_target=actionpack/lib/action_controller/metal.rb
method_in_class_with() {
  step outline mz outline actionpack/lib/action_controller/metal.rb
  step show mz show --line 249 --context 15 actionpack/lib/action_controller/metal.rb
}
method_in_class_without() {
  step read read_file actionpack/lib/action_controller/metal.rb
}

# Find ActiveModel::Errors#initialize among many same-named definitions.
def_body_ambiguous_target=activemodel/lib/active_model/errors.rb
def_body_ambiguous_with() {
  step defs mz defs --path activemodel/lib initialize
  step show mz show --line 115 --context 20 activemodel/lib/active_model/errors.rb
}
def_body_ambiguous_without() {
  step rg rg -n --sort path 'def initialize' activemodel/lib
  step read read_file activemodel/lib/active_model/errors.rb
}

# Verify shared evidence in addition to the intended file path.
def_body_check() { require_output 'def save(**options' 'create_or_update(**options'; }
refs_check() { require_output 'def assert_valid_keys' 'options.assert_valid_keys(:words_connector'; }
find_file_check() { require_output "$find_file_target"; }
outline_check() { require_output 'pluralize' 'singularize' 'deconstantize'; }
method_in_class_check() { require_output 'def dispatch(name, request, response)' 'request.commit_flash'; }
def_body_ambiguous_check() { require_output 'def initialize(base)' '@errors = []'; }

# Identify the three enclosing methods for assert_valid_keys in this file.
callers_target=activemodel/lib/active_model/callbacks.rb
callers_with() {
  step refs mz refs --path "$callers_target" assert_valid_keys
  step outline "$MZCI" outline --db "$DB" -q "$callers_target"
}
callers_without() {
  step rg rg -n -B 2 -w assert_valid_keys "$callers_target"
}
callers_impact() {
  step impact "$MZCI" impact --db "$DB" --calls --path "$callers_target" assert_valid_keys
}
callers_check() {
  require_output _define_before_model_callback _define_around_model_callback \
    _define_after_model_callback 'options.assert_valid_keys(:if, :unless, :prepend)' &&
    [ "$(grep -oF 'options.assert_valid_keys(:if, :unless, :prepend)' "$cond_out" | wc -l)" -eq 3 ]
}
