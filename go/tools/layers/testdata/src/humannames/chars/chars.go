package chars

const noTime = "￿" // want `U\+FFFF`

const zero = "a​b" // want `U\+200B`

const escaped = "\uffff"

// A plain comment with no odd character.
const plain = "text"
