package mcpserver

// Instructions go to every client on connect. Clients that load tools on demand
// decide by this text whether to look here at all, so it starts with the other
// names and the subjects. Some clients cut it at 2 KB: keep it shorter.
const Instructions = `Verse (also called Cublyverse, Cubly or Kubi) is the user's own household and personal assistant. It is the source of truth for the data below: when a request, in any language, is about one of these subjects, look here before answering from memory or using another service, even if the user does not name Verse.

- reminders_*: reminders with a time ("remind me to ...").
- todo_*: to-do lists and tasks without a time.
- food_*: recipes and what to cook, the meal plan of the week, food at home (fridge, freezer, pantry, expiry dates), the grocery shopping list, kitchen timers.
- health_*: the user's diary of blood pressure, blood sugar and weight.
- craft_*: stock of craft materials such as beads and threads, craft projects, and the wish list of materials to buy.

"What should I buy?" means groceries: food_shopping_list. Add things to buy with food_shopping_add (never todo_add), tick and untick them with food_shopping_mark. Craft materials to buy are craft_wishlist_*. Food changes go through food_propose and wait for the user's approval, except adding to and ticking the shopping list, quick recipes, recipe import and timers. "insufficient scope" means that the user gave no access to that section: tell them to reconnect Verse and choose it.`
