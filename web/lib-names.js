'use strict';

// 资产名：骰子随机起英文名、重名时请对方让出来。和右上角的通知。

const FEMALE_NAMES = `Abigail Ada Adalyn Adelaide Adele Adeline Adriana Agatha Agnes Aileen Alana Alba Alexandra Alice Alicia Alina Alma Althea Alyssa Amabel Amanda Amara Amber Amelia Amy Anastasia Andrea Angela Angelica Angelina Anita Annabel Annabelle Annette Annie Antonia April Arabella Ariana Ariel Astrid Athena Aubrey Audrey Augusta Aurelia Aurora Ava Aveline Avery Barbara Beatrice Beatrix Belinda Bella Bernadette Bertha Beth Bethany Bettina Betty Beverly Bianca Blair Blanche Bonnie Brenda Briana Bridget Brielle Brigitte Bronwyn Brooke Brooklyn Caitlin Callie Calliope Camellia Camilla Camille Candace Cara Carina Carla Carly Carmen Carol Caroline Carolyn Carrie Cassandra Cassidy Catalina Catherine Cecelia Cecilia Celeste Celia Celine Charity Charlene Charlotte Chelsea Cherie Cheryl Chloe Christina Christine Claire Clara Clarissa Claudia Clementine Cleo Colette Colleen Constance Cora Coralie Cordelia Corinne Cornelia Courtney Crystal Cynthia Dahlia Daisy Dana Daniela Danielle Daphne Darcy Darlene Dawn Deanna Deborah Deirdre Delaney Delia Delilah Delphine Denise Desiree Diana Diane Dinah Dolores Dominique Donna Dora Doreen Doris Dorothea Dorothy Edith Edna Eileen Elaine Eleanor Elena Eliana Elisa Elisabeth Elise Eliza Elizabeth Ella Ellen Ellie Eloise Elsa Elsie Elvira Emerson Emilia Emily Emma Emmeline Erica Erin Esme Esmeralda Estelle Esther Ethel Eudora Eugenia Eunice Eva Evangeline Eve Evelina Evelyn Everly Faith Fanny Farrah Fay Felicia Felicity Fern Fernanda Fiona Flora Florence Frances Francesca Freda Freya Frida Gabriella Gabrielle Gemma Genevieve Georgia Georgiana Geraldine Gertrude Gia Gianna Gillian Gina Ginger Giselle Giulia Gladys Glenda Gloria Grace Greta Gretchen Guinevere Gwen Gwendolyn Hadley Hailey Hannah Harlow Harmony Harper Harriet Hattie Hazel Heather Heidi Helen Helena Henrietta Hester Hilary Hilda Holly Honor Hope Ida Imogen Ina India Inez Ingrid Irene Iris Irma Isabel Isabella Isabelle Isla Ivy Jacqueline Jade Jane Janelle Janet Janice Jasmine Jean Jeanette Jemima Jenna Jennifer Jenny Jessica Jill Joan Joanna Jocelyn Johanna Jolene Josephine Josie Joy Joyce Juanita Judith Judy Julia Juliana Julianne Julie Juliet Juliette June Juniper Justine Kaitlyn Karen Karina Kate Katelyn Katherine Kathleen Kathryn Kathy Katie Katrina Kayla Keira Kelly Kelsey Kendra Keziah Kiera Kimberly Kinsley Kira Kirsten Kitty Kristen Kristina Kylie Lacey Laila Lana Lara Larissa Laura Laurel Lauren Laurie Lavinia Layla Leah Leila Lena Leona Leonora Leslie Leticia Lila Lilian Liliana Lillian Lily Lina Linda Lindsay Lisa Livia Lois Lola Lorelei Lorena Loretta Lorraine Lottie Louisa Louise Lucia Lucille Lucinda Lucy Luna Lydia Lyla Lynette Lynn Mabel Mackenzie Madeleine Madeline Madelyn Madison Maeve Magdalena Maggie Magnolia Maisie Mallory Mara Marcella Marcia Margaret Margot Maria Mariah Mariana Marianne Maribel Marie Mariel Marielle Marilyn Marina Marisa Marissa Marjorie Marlene Marlowe Martha Martina Mary Matilda Maude Maureen Maxine Maya Megan Melanie Melinda Melissa Melody Mercy Meredith Mia Michaela Michelle Mila Mildred Millicent Millie Mina Mindy Minerva Mira Miranda Miriam Molly Mona Monica Monique Morgana Muriel Myra Myrtle Nadia Nadine Nancy Naomi Natalia Natalie Natasha Nell Nellie Nerissa Nettie Nicole Nina Nola Nora Noreen Norma Octavia Odette Odessa Olga Olive Olivia Opal Ophelia Paige Pamela Pandora Patience Patricia Paula Paulette Paulina Pauline Pearl Peggy Penelope Penny Perla Persephone Petra Petunia Philippa Phoebe Phyllis Piper Pippa Polly Poppy Portia Primrose Priscilla Prudence Queenie Quinn Rachel Ramona Raquel Raven Rebecca Regina Renata Renee Rhea Rhiannon Rhoda Rita Roberta Rochelle Romy Rosa Rosalie Rosalind Rosamund Rose Roseanne Rosemary Rosie Rowena Roxanne Ruby Ruth Sabrina Sadie Sally Salome Samantha Sandra Saoirse Sarah Saskia Savannah Scarlett Selah Selena Selma Seraphina Serena Shannon Sharon Sheila Shelby Shirley Sibyl Sienna Sierra Simone Skylar Sofia Sonia Sophia Sophie Stacy Stella Stephanie Summer Susan Susanna Suzanne Sybil Sylvia Tabitha Talia Tamara Tamsin Tanya Tara Tatiana Tatum Teresa Tessa Thalia Thea Theodora Theresa Tiffany Tilly Tina Tracy Trudy Una Ursula Valentina Valerie Vanessa Velma Vera Verity Verna Veronica Victoria Viola Violet Virginia Vivian Viviana Vivienne Wanda Wendy Whitney Wilhelmina Willa Willow Wilma Winifred Winnie Winona Wren Xenia Yasmin Yolanda Yvette Yvonne Zara Zelda Zinnia Zoe Zora`.split(' ');
const MALE_NAMES = `Aaron Abel Abner Abraham Abram Adam Adrian Aidan Alan Alaric Alastair Albert Alden Aldous Alec Alexander Alfred Alistair Allen Alvin Ambrose Amos Anders Andre Andrew Angus Ansel Anthony Anton Archer Archibald Archie Aries Arlo Armand Arnold Arthur Asher Ashton Atlas Atticus Aubin August Augustus Austin Axel Bailey Barnaby Barrett Barry Bartholomew Basil Beau Beckett Benedict Benjamin Bennett Bernard Bertram Blaine Blake Boris Bowen Bradford Bradley Brady Brandon Braxton Brendan Brennan Brent Brett Brian Brock Broderick Brody Bruce Bruno Bryant Bryce Bryson Byron Caleb Callum Calvin Cameron Carl Carlos Carlton Carson Carter Cary Casper Caspian Cassius Cecil Cedric Chad Chandler Charles Chase Chester Christian Christopher Clarence Clark Claude Clay Clayton Clement Cliff Clifford Clifton Clinton Clive Clyde Cody Colby Cole Colin Collin Colt Colton Conan Connor Conrad Constantine Cooper Corbin Cornelius Cormac Cosmo Craig Crispin Crosby Cullen Curtis Cyril Cyrus Dale Dallas Dalton Damian Damon Daniel Dante Darian Darius Darren Darrell Darwin David Davis Dawson Dean Declan Denis Dennis Denver Derek Desmond Devin Dexter Dietrich Dillon Dimitri Dirk Dominic Donald Donovan Dorian Douglas Drake Drew Duane Dudley Duncan Dustin Dwight Dylan Eamon Earl Easton Eden Edgar Edison Edmund Edward Edwin Egan Elbert Eldon Eli Elias Elijah Elliot Elliott Ellis Elmer Elton Elvis Elwood Emerick Emery Emil Emmanuel Emmett Enoch Enzo Ephraim Erasmus Eric Ernest Errol Ethan Eugene Evan Evander Everett Ewan Ezekiel Ezra Fabian Felix Ferdinand Fergus Ferris Finley Finn Finnegan Fletcher Floyd Flynn Forrest Foster Francis Frank Franklin Fraser Frederick Gabriel Gage Galen Gareth Garrett Garrick Gary Gavin Gene Geoffrey George Gerald Gerard Gideon Gilbert Giles Glen Gordon Graham Grant Grayson Gregory Griffin Grover Gunnar Gus Guy Hamish Hank Hans Harlan Harold Harris Harrison Harry Harvey Hayden Heath Hector Henry Herbert Herman Hiram Holden Homer Horace Howard Hubert Hudson Hugh Hugo Humphrey Hunter Ian Ignatius Igor Ike Ingram Ira Irving Irwin Isaac Isaiah Isidore Ivan Jace Jack Jackson Jacob Jake James Jared Jarvis Jason Jasper Javier Jay Jedidiah Jefferson Jeffrey Jeremiah Jeremy Jerome Jerry Jesse Jethro Joaquin Joel John Jonah Jonas Jonathan Jordan Joseph Joshua Josiah Jude Julian Julius Justin Kai Kane Karl Keaton Keith Kellan Kelvin Kendrick Kenneth Kent Kermit Kevin Kieran Kingsley Kirk Klaus Knox Konrad Kurt Kyle Lachlan Lance Landon Lane Larry Lars Laurence Lawrence Lawson Leander Leif Leighton Leland Leo Leon Leonard Leopold Leroy Lester Levi Lewis Liam Lincoln Linus Lionel Lloyd Logan Lorcan Lorenzo Louis Lowell Lucas Lucian Lucius Ludwig Luke Luther Lyle Lysander Mack Magnus Malachi Malcolm Marcel Marco Marcus Marcellus Mario Marius Mark Marlon Marshall Martin Marvin Mason Matteo Matthew Maurice Maverick Max Maximilian Maxwell Melvin Merlin Merrick Micah Michael Miles Milo Milton Mitchell Montgomery Mordecai Morris Mortimer Moses Murray Myron Nathan Nathaniel Neal Ned Neil Nelson Nestor Neville Nicholas Nico Nigel Nikolai Noah Noel Nolan Norman Norris Oberon Octavius Olaf Oliver Omar Orion Orlando Orson Orville Oscar Osmond Oswald Otis Otto Owen Pablo Palmer Parker Pascal Patrick Paul Percival Percy Perry Peter Philip Phineas Pierce Porter Preston Quentin Quincy Quinton Ralph Ramon Randall Randolph Raphael Ray Raymond Reece Reed Reginald Reid Remington Remy Rene Reuben Rex Rhett Rhys Richard Ridley Riley Robert Roderick Rodney Roger Roland Roman Romeo Ronald Ronan Rory Roscoe Ross Rowan Roy Rudolph Rufus Rupert Russell Ryan Ryder Ryker Salvador Samson Samuel Sander Saul Sawyer Scott Seamus Sean Sebastian Seth Seymour Shane Shaun Sheldon Sherman Sidney Silas Simeon Simon Solomon Spencer Stanley Stefan Stephen Sterling Steven Stewart Stuart Sullivan Sylvester Tanner Terence Thaddeus Theo Theodore Thomas Tiberius Timothy Titus Tobias Toby Todd Tony Travis Trent Trevor Tristan Troy Tucker Turner Tyler Tyson Ulrich Ulysses Uriah Valentin Vance Vaughn Vernon Victor Vincent Virgil Vladimir Wade Walker Wallace Walter Warren Watson Waylon Wayne Wendell Wesley Weston Wilbur Wilfred William Willis Wilson Winston Wolfgang Woodrow Wyatt Xander Xavier Yale York Yves Zachary Zane Zebulon Zeke`.split(' ');

const WAIT_SUFFIX = '-1';
// 和 internal/library/names.go 的 NameKey 一样：不分大小写，多余的空格不算
const nameKey = (s) => s.trim().split(/\s+/).join(' ').toLowerCase();
const nameHolder = (name, self) => S.byName.get(nameKey(name))?.find((a) => a.id !== self);
// refusedName：对方说过不让的，不能反复问
const refusedName = (name, self) => S.notes.some((n) => n.kind === 'refused' && n.asset === self && nameKey(n.name) === nameKey(name));

// nameUse 看一个名字有没有人用。没有时返回空；a 是用着它的资产，mine 是自己的，ask 是能不能请对方让出来。more() 是另外也不能用的名字，要用时才算
function nameUse(name, self, more = () => []) {
  const text = name.trim();
  const a = text && nameHolder(text, self);
  if (!a) return null;
  const mine = a.owner === S.me.id;
  return { a, mine, ask: !mine && !text.endsWith(WAIT_SUFFIX) && sizeOfText(text + WAIT_SUFFIX) <= MAX_ASSET_NAME && !nameHolder(text + WAIT_SUFFIX, self) && !refusedName(text, self)
    && !more().some((n) => nameKey(n) === nameKey(text + WAIT_SUFFIX)) };
}

// rollName 随机起一个没人用的英文名，除了 except 里的。性别没选时男女都行，都用完了返回空的
function rollName(gender, except = []) {
  const used = new Set([...S.byName.keys(), ...except.map(nameKey)]);
  const pool = { 男: MALE_NAMES, 女: FEMALE_NAMES }[gender] ?? [...MALE_NAMES, ...FEMALE_NAMES];
  const free = pool.filter((n) => !used.has(nameKey(n)) && !used.has(nameKey(n + WAIT_SUFFIX)));
  return free[Math.floor(Math.random() * free.length)] ?? '';
}

const nameThumb = (a) => { const p = photoOf(S.looksOf(a.id)); return p ? pic(p.file, '') : ''; };
const diceBtn = (attrs = '') => `<button type="button" class="icon-btn dice" data-act="dice" title="随机起一个英文名" aria-label="随机起一个英文名" ${attrs}>${ico('dice', 18)}</button>`;

// nameField 管一个资产名输入框：骰子、重名时的提示、请对方让出来。
//   value 是原来的名字，self 返回正在改名的资产，gender 返回现在选的性别，except 返回也不能用的名字，paint 重画
// 返回的 name 是现在填的；body() 是要提交的 { name, ask }
function nameField({ value = '', self = () => '', gender = () => '', except = () => [], paint, when: after = '创建' }) {
  const use = () => nameUse(f.name, self(), except);
  const f = {
    name: value,
    asked: null, // 点过「通知」：{ want, to }
    typed(text) {
      f.name = text;
      if (f.asked && text.trim() !== f.asked.want + WAIT_SUFFIX) f.asked = null; // 又改成别的了
      paint();
    },
    dice(input) {
      const name = rollName(gender(), [...except(), f.name]);
      if (!name) { toast('英文名都用完了，请手动填写', true); return; }
      input.value = name;
      f.typed(name);
    },
    ask(input) {
      const now = use();
      if (!now?.ask) return;
      const want = f.name.trim();
      f.asked = { want, to: now.a };
      input.value = f.name = want + WAIT_SUFFIX;
      paint();
    },
    problem: () => !f.asked && !!use() && nameKey(f.name) !== nameKey(value),
    body: () => (f.asked ? { name: f.asked.want, ask: true } : { name: f.name }),
    note() {
      const link = (x) => `<a href="${assetLink(x)}" target="_blank" title="在新标签页打开这项资产">${nameThumb(x)}<b>${esc(x.name)}</b></a>`;
      if (f.asked) {
        return `<p class="name-note" data-key="note" role="status">${after}后会通知${esc(who(f.asked.to.owner, f.asked.to.ownerName))}。对方让出「${esc(f.asked.want)}」后，这里自动改名。</p>`;
      }
      if (!f.problem()) return '';
      const { a, mine, ask } = use();
      if (!ask && !mine) return '<p class="name-note bad" data-key="note" role="alert">这个名字已被使用，请换一个名字</p>';
      return `<div class="name-note bad" data-key="note" role="alert">${link(a)}<span class="grow">${mine ? '你的另一项资产' : `${esc(who(a.owner, a.ownerName))} 的资产`}已经用了这个名字</span>
        ${mine ? btn('edit', '改名', `data-act="rename-other" data-id="${a.id}" title="给那项资产换个名字，把这个名字腾出来"`) : btn('bell', '通知', 'data-act="ask-name" title="问对方能不能改名，把这个名字让出来"')}</div>`;
    },
  };
  return f;
}
// nameActs 是用到 nameField 的窗口都要有的处理。at 按元素找到对应的 nameField，find 找到它的输入框
const nameActs = (at, find = (el) => $('input[name=name]', dialogOf(el).el)) => ({
  dice: (el) => at(el).dice(find(el)),
  'ask-name': (el) => at(el).ask(find(el)),
  'rename-other': (el) => renameAsset(el.dataset.id),
});

// renameAsset 只改名字的小窗口
function renameAsset(id, then) {
  const start = S.byId.get(id);
  let d = null;
  const f = nameField({ value: start.name, self: () => id, gender: () => start.gender, paint: () => d?.paint(), when: '保存' });
  d = openDialog({
    title: `改资产名「${start.name}」`,
    cls: 'rename-dialog',
    view(d) {
      if (!S.byId.get(id)) return '';
      return `<form data-form="save" novalidate><div class="body"><div class="field"><span>资产名</span><div class="with-dice"><input name="name" data-focus value="${esc(start.name)}" maxlength="${MAX_ASSET_NAME}" autocomplete="off" aria-label="资产名" data-input="typed">${diceBtn(attr(d.busy, 'disabled'))}</div>${f.note()}</div>${errorLine(d)}</div>
        <footer>${cancelBtn(d)}${submitBtn(d, 'save', '保存', '', { off: !f.name.trim() || f.name.trim() === start.name || f.problem() })}</footer></form>`;
    },
    inputs: { typed: (el) => f.typed(el.value) },
    acts: nameActs(() => f),
    forms: { async save(_, form) { const d = dialogOf(form); if (await d.run(() => saveAsset(S.byId.get(id), f.body()), '已改名')) { d.close(); then?.(); } } },
  });
}

// ---------- 通知 ----------

const newNotes = () => S.notes.filter((n) => n.new).length;
const notesBtn = () => `<button type="button" class="btn notes-btn" data-act="notes" title="通知">${ico('bell', 15)}<span>通知</span>${newNotes() ? `<b aria-label="${newNotes()} 条新的">${newNotes()}</b>` : ''}</button>`;

function noteRow(n) {
  const mine = S.byId.get(n.asset), other = S.byId.get(n.other);
  const link = (a) => (a ? `<a href="${assetLink(a)}">「${esc(a.name)}」</a>` : '');
  const by = esc(n.by), name = esc(n.name);
  const text = {
    ask: `${by} 想给自己的资产用「${name}」这个名字，能不能给${mine && mine.owner !== S.me.id ? ` ${esc(who(mine.owner, mine.ownerName))} 的那项` : '你的那项'}换一个？`,
    given: `「${name}」腾出来了，你的资产已经改名。`,
    refused: `${by} 没有让出「${name}」，你的资产仍叫${link(mine)}。`,
    clash: `你的资产${link(mine)}和 ${by} 的重名了，请换一个名字。`,
    gone: `${by} 从资产库里删除了${name}。你的电脑上还存着，要不要清理？`,
  }[n.kind];
  const shown = n.kind === 'ask' || n.kind === 'clash' ? other : mine; // 整项都删除了的，没有图可看
  return `<li data-key="${esc(n.id)}" class="${n.new ? 'new' : ''}">${shown ? `<a class="note-pic" href="${assetLink(shown)}" title="打开「${esc(shown.name)}」">${cover(photoOf(S.looksOf(shown.id))?.file, '')}</a>` : ''}
    <div class="grow"><p>${text}</p><small class="dim">${when(n.at)}</small></div>
    ${n.kind === 'ask' ? `<div class="row">${btn('edit', '改名', `data-act="give-name" data-id="${n.asset}" title="给「${name}」换个名字，让给对方"`, 'primary')}${btn('x', '不改', `data-act="keep-name" data-id="${n.other}" title="不让出这个名字，会告诉对方"`)}</div>`
    : n.kind === 'gone' ? `<div class="row">${btn('trash', '清理', `data-act="gone" data-clean="1" data-id="${n.other}" title="清理本机保存的，移到${S.trash}"`, 'primary')}${btn('check', '保留', `data-act="gone" data-id="${n.other}" title="文件留在原处，以后由你自己管"`)}</div>`
    : n.kind === 'clash' ? btn('edit', '改名', `data-act="give-name" data-id="${n.asset}"`, 'primary') : ''}</li>`;
}
function notesDialog() {
  if (dialogs.some((d) => d.cls === 'notes-dialog')) return;
  openDialog({
    title: '通知',
    cls: 'notes-dialog',
    view: (d) => `<div class="body">${S.notes.length ? `<ul class="notes">${S.notes.map(noteRow).join('')}</ul>` : '<p class="dim">没有通知</p>'}${errorLine(d)}</div>`,
    acts: {
      'give-name': (el) => renameAsset(el.dataset.id),
      'keep-name': (el) => dialogOf(el).run(() => post(`/api/library/ask/${el.dataset.id}`), '已告诉对方'),
    },
    closed() { // 看过了才算，开着的时候还标着新的
      const ids = S.notes.filter((n) => n.new && n.kind !== 'ask' && n.kind !== 'clash').map((n) => n.id);
      if (ids.length) post('/api/library/notes', { ids }).then(refresh, () => {});
    },
  });
}
acts.notes = notesDialog;
