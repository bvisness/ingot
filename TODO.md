# bflags TODO

- [ ] Array values
- [ ] Subcommands
  - Add `,command` option to flags
    - Only valid on structs
  - Use `bflags.Command` type for discriminator, signals existence of subcommands, must come before positional args
    - If first arg matches a subcommand, dispatch parsing to subcommand, otherwise assume no subcommand.
  - Mutually compatible with other options subject to above validation rules
- [x] Command-level help text
  - Use special `bflags.Help` type as sentinel, that way field names don't matter
  - More than one `bflags.Help` is an error
- [ ] Make terminology consistent: args vs. flags vs. params

# Ingot TODO
