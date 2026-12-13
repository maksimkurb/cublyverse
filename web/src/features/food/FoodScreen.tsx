import { usePageTitle } from "../../router/router";
import { SpaceButton, SpaceState } from "../workspaces/SpaceBar";
import { useCurrentWorkspace } from "../workspaces/selection";

/**
 * «Покушать»: the screens arrive with their own stories (F8); for now the
 * module only has its spaces, so people can create one and invite members.
 */
export default function FoodScreen() {
  usePageTitle("Покушать");
  const space = useCurrentWorkspace("food");

  return (
    <div className="page">
      <header className="page__head page__head--bar">
        <h1 className="page__title">Покушать</h1>
        <SpaceButton app="food" space={space} />
      </header>

      <SpaceState app="food" space={space} />
    </div>
  );
}
