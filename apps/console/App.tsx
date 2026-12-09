import { mount } from "nsh";
import { Window } from "nsh/desktop";
import { Root } from "./src/Root";

mount(() => (
  <Window
    id="main"
    title="Meerkat"
    defaultSize={{ width: 1200, height: 820 }}
    minSize={{ width: 640, height: 480 }}
    restoreBounds
    titleBar={{ style: "hidden" }}
  >
    <Root />
  </Window>
));
