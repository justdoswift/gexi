package main

import (
	"bytes"
	"embed"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strconv"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Chrome glyphs are alpha masks tinted at use, so one asset serves both
// themes. scripts/render-icons.swift draws them from Apple's SF Symbols;
// this branch swaps in IconMCP's outlines, rendered by
// scripts/render-iconmcp.mjs from the definitions in icons/iconmcp.json.
//
//go:embed icons/*.png
var iconFiles embed.FS

// Agent marks are the vendors' filled logos, not stroke icons: the pane can
// then show which agent runs there instead of a generic terminal glyph.
type logoMark struct {
	viewBox string
	body    string
}

var logoMarks = map[string]logoMark{
	// fx uses a compact four-point mark in the same template style as the
	// other monochrome agents; the app chrome tints it with the text color.
	"fx": {"0 0 24 24", `<path d="M12 1.8l2.4 7.8L22.2 12l-7.8 2.4L12 22.2l-2.4-7.8L1.8 12l7.8-2.4z"/>`},
	// Dim's mark, the official DimAgent one its web workspace and desktop icon
	// draw: one open ring with a gap at the lower left, monochrome, so it
	// follows the chrome's text colour like the other template marks.
	"dim":    {"0 0 45 32", `<path d="M30.5753 0.061063C24.084 -0.350713 17.6572 1.3463 12.0353 4.35976C5.50548 7.916 -1.94527 14.9536 0.463184 22.9957C2.3951 28.848 9.11815 30.9755 14.8817 30.9755C17.8697 31.0254 18.1981 26.8827 15.223 26.5021C14.3923 26.4085 13.2267 26.3523 12.4088 26.1839C6.3362 25.1045 3.08415 21.1802 6.96729 15.6524C11.0179 10.1808 18.1273 7.04878 24.889 6.15036C32.3526 5.07724 42.463 8.11566 35.7206 16.6569C34.1557 18.5723 32.1079 20.1944 29.8926 21.5046C29.2487 21.8852 28.4244 21.4422 28.4244 20.7123V16.8378C28.4244 15.2718 27.1171 14.0053 25.5008 14.0053C23.8844 14.0053 22.5771 15.2718 22.5771 16.8378V29.1599C22.5771 30.7259 23.8844 31.9924 25.5008 31.9924C26.8145 31.9924 27.9221 31.1564 28.2892 30.0022C28.4308 29.5654 28.7335 29.1973 29.1714 29.0164C29.6544 28.8168 30.1309 28.6046 30.6075 28.3863C36.5835 25.4976 42.4114 20.9868 44.1502 14.3297C46.1336 5.66371 38.6249 0.52899 30.5753 0.061063Z"/>`},
	"claude": {"0 0 24 24", `<path d="m4.7144 15.9555 4.7174-2.6471.079-.2307-.079-.1275h-.2307l-.7893-.0486-2.6956-.0729-2.3375-.0971-2.2646-.1214-.5707-.1215-.5343-.7042.0546-.3522.4797-.3218.686.0608 1.5179.1032 2.2767.1578 1.6514.0972 2.4468.255h.3886l.0546-.1579-.1336-.0971-.1032-.0972L6.973 9.8356l-2.55-1.6879-1.3356-.9714-.7225-.4918-.3643-.4614-.1578-1.0078.6557-.7225.8803.0607.2246.0607.8925.686 1.9064 1.4754 2.4893 1.8336.3643.3035.1457-.1032.0182-.0728-.164-.2733-1.3539-2.4467-1.445-2.4893-.6435-1.032-.17-.6194c-.0607-.255-.1032-.4674-.1032-.7285L6.287.1335 6.6997 0l.9957.1336.419.3642.6192 1.4147 1.0018 2.2282 1.5543 3.0296.4553.8985.2429.8318.091.255h.1579v-.1457l.1275-1.706.2368-2.0947.2307-2.6957.0789-.7589.3764-.9107.7468-.4918.5828.2793.4797.686-.0668.4433-.2853 1.8517-.5586 2.9021-.3643 1.9429h.2125l.2429-.2429.9835-1.3053 1.6514-2.0643.7286-.8196.85-.9046.5464-.4311h1.0321l.759 1.1293-.34 1.1657-1.0625 1.3478-.8804 1.1414-1.2628 1.7-.7893 1.36.0729.1093.1882-.0183 2.8535-.607 1.5421-.2794 1.8396-.3157.8318.3886.091.3946-.3278.8075-1.967.4857-2.3072.4614-3.4364.8136-.0425.0304.0486.0607 1.5482.1457.6618.0364h1.621l3.0175.2247.7892.522.4736.6376-.079.4857-1.2142.6193-1.6393-.3886-3.825-.9107-1.3113-.3279h-.1822v.1093l1.0929 1.0686 2.0035 1.8092 2.5075 2.3314.1275.5768-.3218.4554-.34-.0486-2.2039-1.6575-.85-.7468-1.9246-1.621h-.1275v.17l.4432.6496 2.3436 3.5214.1214 1.0807-.17.3521-.6071.2125-.6679-.1214-1.3721-1.9246L14.38 17.959l-1.1414-1.9428-.1397.079-.674 7.2552-.3156.3703-.7286.2793-.6071-.4614-.3218-.7468.3218-1.4753.3886-1.9246.3157-1.53.2853-1.9004.17-.6314-.0121-.0425-.1397.0182-1.4328 1.9672-2.1796 2.9446-1.7243 1.8456-.4128.164-.7164-.3704.0667-.6618.4008-.5889 2.386-3.0357 1.4389-1.882.929-1.0868-.0062-.1579h-.0546l-6.3385 4.1164-1.1293.1457-.4857-.4554.0608-.7467.2307-.2429 1.9064-1.3114Z"/>`},
	"codex":  {"0 0 24 24", `<path d="M22.2819 9.8211a5.9847 5.9847 0 0 0-.5157-4.9108 6.0462 6.0462 0 0 0-6.5098-2.9A6.0651 6.0651 0 0 0 4.9807 4.1818a5.9847 5.9847 0 0 0-3.9977 2.9 6.0462 6.0462 0 0 0 .7427 7.0966 5.98 5.98 0 0 0 .511 4.9107 6.051 6.051 0 0 0 6.5146 2.9001A5.9847 5.9847 0 0 0 13.2599 24a6.0557 6.0557 0 0 0 5.7718-4.2058 5.9894 5.9894 0 0 0 3.9977-2.9001 6.0557 6.0557 0 0 0-.7475-7.073zm-9.022 12.6081a4.4755 4.4755 0 0 1-2.8764-1.0408l.1419-.0804 4.7783-2.7582a.7948.7948 0 0 0 .3927-.6813v-6.7369l2.02 1.1686a.071.071 0 0 1 .038.052v5.5826a4.504 4.504 0 0 1-4.4945 4.4944zm-9.6607-4.1254a4.4708 4.4708 0 0 1-.5346-3.0137l.142.0852 4.783 2.7582a.7712.7712 0 0 0 .7806 0l5.8428-3.3685v2.3324a.0804.0804 0 0 1-.0332.0615L9.74 19.9502a4.4992 4.4992 0 0 1-6.1408-1.6464zM2.3408 7.8956a4.485 4.485 0 0 1 2.3655-1.9728V11.6a.7664.7664 0 0 0 .3879.6765l5.8144 3.3543-2.0201 1.1685a.0757.0757 0 0 1-.071 0l-4.8303-2.7865A4.504 4.504 0 0 1 2.3408 7.8956zm16.5963 3.8558L13.1038 8.364 15.1192 7.2a.0757.0757 0 0 1 .071 0l4.8303 2.7913a4.4944 4.4944 0 0 1-.6765 8.1042v-5.6772a.79.79 0 0 0-.407-.667zm2.0107-3.0231l-.142-.0852-4.7735-2.7818a.7759.7759 0 0 0-.7854 0L9.409 9.2297V6.8974a.0662.0662 0 0 1 .0284-.0615l4.8303-2.7866a4.4992 4.4992 0 0 1 6.6802 4.66zM8.3065 12.863l-2.02-1.1638a.0804.0804 0 0 1-.038-.0567V6.0742a4.4992 4.4992 0 0 1 7.3757-3.4537l-.142.0805L8.704 5.459a.7948.7948 0 0 0-.3927.6813zm1.0976-2.3654l2.602-1.4998 2.6069 1.4998v2.9994l-2.5974 1.4997-2.6067-1.4997Z"/>`},
	"omp":    {"0 0 64 64", `<defs><linearGradient id="omp" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#ed4abf"/><stop offset=".5" stop-color="#9b4dff"/><stop offset="1" stop-color="#5ad8e6"/></linearGradient></defs><path fill="url(#omp)" d="M14 16h36v8H40v32h-8V24h-6v22h-8V24h-4z"/>`},
	"devin":  {"0 0 425 425", `<path d="M70 159.333V91.3471C70 88.3592 71.594 85.5983 74.1816 84.1044L133.043 50.1205C135.631 48.6265 138.819 48.6265 141.407 50.1205L200.269 84.1044C202.856 85.5983 204.45 88.3592 204.45 91.3471V126.068C204.708 137.606 210.806 148.734 221.531 154.926C232.256 161.117 244.942 160.834 255.063 155.289L285.132 137.929C287.719 136.435 290.907 136.435 293.495 137.929L352.357 171.913C354.944 173.406 356.538 176.167 356.538 179.155V247.123C356.538 250.111 354.944 252.872 352.357 254.366L293.495 288.35C290.907 289.844 287.719 289.844 285.132 288.35L255.306 271.13C245.146 265.456 232.344 265.117 221.534 271.358C210.809 277.55 204.711 288.678 204.453 300.215V334.926C204.453 337.914 202.859 340.675 200.271 342.169L141.41 376.153C138.822 377.647 135.634 377.647 133.046 376.153L74.1845 342.169C71.5969 340.675 70.0028 337.914 70.0028 334.926V266.959C70.0029 263.971 71.5969 261.21 74.1845 259.716L133.046 225.732C135.634 224.238 138.822 224.238 141.41 225.732L171.547 243.132C181.656 248.638 194.306 248.906 205.005 242.729C215.815 236.488 221.922 225.231 222.088 213.595C221.83 202.057 215.732 189.737 205.008 183.545C194.283 177.353 181.597 177.636 171.476 183.181L141.269 200.72C138.67 202.229 135.461 202.228 132.864 200.716L74.1576 166.562C71.5835 165.065 70 162.311 70 159.333Z"/>`},
	"grok":   {"0 0 512 512", `<path d="M210.484 312.759L343.465 210.383C349.984 205.364 359.302 207.322 362.408 215.117C378.758 256.231 371.454 305.64 338.925 339.563C306.397 373.487 261.137 380.927 219.768 363.983L174.577 385.803C239.394 432.008 318.104 420.581 367.289 369.251C406.303 328.564 418.386 273.104 407.088 223.091L407.19 223.198C390.807 149.726 411.218 120.359 453.03 60.3072C454.02 58.8833 455.01 57.4595 456 56L400.978 113.382V113.204L210.45 312.794"/><path d="M183.042 337.641C136.519 291.294 144.54 219.567 184.236 178.203C213.59 147.59 261.683 135.096 303.666 153.464L348.755 131.75C340.632 125.627 330.221 119.042 318.275 114.414C264.277 91.2407 199.63 102.774 155.735 148.516C113.513 192.549 100.236 260.254 123.036 318.027C140.069 361.206 112.148 391.748 84.0229 422.575C74.0561 433.503 64.0553 444.431 56 456L183.007 337.677"/>`},
	"droid":  {"0 0 508 508", `<path d="M321.997 150.712C321.401 150.568 320.844 150.299 320.363 149.925C319.883 149.551 319.491 149.08 319.215 148.544C318.938 148.008 318.783 147.42 318.76 146.821C318.738 146.22 318.848 145.624 319.084 145.07C327.226 125.716 330.819 110.23 325.021 103.747C309.666 86.5471 248.085 120.749 228.451 132.333C227.925 132.642 227.337 132.837 226.728 132.903C226.118 132.969 225.501 132.906 224.918 132.719C224.336 132.531 223.801 132.223 223.351 131.815C222.902 131.407 222.548 130.909 222.313 130.356C214.06 111.043 205.384 97.6094 196.589 97.0268C173.279 95.4688 154.491 162.187 148.991 183.932C148.844 184.515 148.57 185.06 148.188 185.528C147.805 185.998 147.323 186.381 146.775 186.651C146.227 186.921 145.626 187.072 145.012 187.094C144.399 187.116 143.788 187.009 143.221 186.778C123.406 178.825 107.545 175.316 100.914 180.98C83.305 195.978 118.315 256.126 130.175 275.304C130.492 275.816 130.692 276.391 130.76 276.987C130.829 277.582 130.765 278.186 130.573 278.755C130.381 279.325 130.065 279.847 129.647 280.286C129.228 280.725 128.718 281.07 128.15 281.298C108.384 289.359 94.6306 297.834 94.0272 306.424C92.439 329.192 160.74 347.544 183.01 352.916C183.605 353.061 184.16 353.33 184.64 353.704C185.118 354.077 185.509 354.548 185.785 355.083C186.061 355.618 186.215 356.205 186.237 356.803C186.26 357.402 186.151 357.998 185.916 358.551C177.773 377.905 174.181 393.398 179.979 399.874C195.334 417.074 256.921 382.877 276.556 371.293C277.081 370.984 277.67 370.789 278.28 370.722C278.889 370.655 279.507 370.717 280.09 370.905C280.673 371.093 281.207 371.402 281.657 371.81C282.106 372.219 282.46 372.717 282.694 373.271C290.947 392.578 299.616 406.012 308.417 406.601C331.728 408.153 350.516 341.44 356.009 319.688C356.157 319.106 356.432 318.562 356.816 318.094C357.2 317.625 357.682 317.243 358.231 316.974C358.779 316.705 359.381 316.554 359.995 316.533C360.608 316.511 361.219 316.619 361.786 316.85C381.601 324.803 397.455 328.304 404.093 322.648C421.702 307.65 386.684 247.495 374.825 228.317C374.51 227.804 374.312 227.229 374.245 226.634C374.177 226.039 374.242 225.436 374.434 224.868C374.626 224.299 374.941 223.777 375.358 223.338C375.775 222.899 376.284 222.552 376.85 222.323C396.623 214.261 410.376 205.786 410.973 197.196C412.568 174.428 344.26 156.078 321.997 150.712ZM295.254 128.885C299.734 136.73 276.646 189 259.474 225.561C259.186 226.172 258.715 226.682 258.121 227.024C257.528 227.365 256.842 227.521 256.155 227.47C255.468 227.419 254.814 227.164 254.28 226.739C253.746 226.314 253.358 225.739 253.169 225.093C246.234 201.322 238.306 173.392 229.824 149.683C229.491 148.752 229.508 147.736 229.871 146.817C230.235 145.897 230.921 145.133 231.808 144.662C252.989 133.363 289.234 118.358 295.254 128.885ZM193.746 135.355C202.589 137.807 224.103 190.714 238.424 228.426C238.664 229.056 238.699 229.742 238.527 230.393C238.354 231.044 237.983 231.627 237.461 232.065C236.939 232.503 236.292 232.775 235.608 232.844C234.923 232.913 234.234 232.775 233.632 232.45C211.501 220.453 185.694 206.159 162.529 195.253C161.622 194.823 160.901 194.093 160.493 193.192C160.085 192.292 160.018 191.279 160.303 190.335C167.12 167.736 181.865 132.069 193.746 135.355ZM126.652 210.04C134.676 205.664 188.197 228.216 225.621 244.989C226.248 245.269 226.771 245.73 227.12 246.31C227.47 246.889 227.629 247.56 227.577 248.23C227.524 248.901 227.264 249.54 226.828 250.062C226.393 250.582 225.805 250.962 225.143 251.147C200.813 257.921 172.211 265.664 147.937 273.949C146.985 274.272 145.946 274.255 145.007 273.9C144.067 273.545 143.286 272.876 142.805 272.011C131.257 251.322 115.867 215.92 126.652 210.04ZM133.275 309.188C135.779 300.551 189.952 279.537 228.562 265.548C229.207 265.315 229.91 265.28 230.576 265.448C231.243 265.617 231.84 265.98 232.288 266.49C232.736 266.999 233.015 267.631 233.085 268.299C233.155 268.968 233.015 269.641 232.682 270.23C220.392 291.846 205.758 317.053 194.592 339.672C194.156 340.561 193.409 341.269 192.486 341.668C191.563 342.068 190.525 342.134 189.557 341.853C166.42 335.235 129.905 320.792 133.275 309.188ZM209.739 374.722C205.252 366.884 228.347 314.608 245.519 278.054C245.806 277.442 246.279 276.931 246.872 276.59C247.465 276.249 248.151 276.093 248.838 276.144C249.525 276.194 250.179 276.45 250.713 276.875C251.247 277.3 251.634 277.874 251.824 278.521C258.759 302.285 266.686 330.222 275.169 353.932C275.499 354.862 275.481 355.877 275.117 356.795C274.752 357.713 274.064 358.475 273.178 358.945C252.004 370.223 215.752 385.256 209.76 374.722H209.739ZM311.247 368.252C302.397 365.807 280.883 312.894 266.562 275.182C266.322 274.55 266.285 273.862 266.458 273.21C266.63 272.559 267.003 271.974 267.526 271.536C268.049 271.097 268.697 270.826 269.382 270.758C270.068 270.69 270.759 270.83 271.361 271.157C293.485 283.154 319.299 297.455 342.457 308.362C343.366 308.789 344.089 309.519 344.497 310.42C344.905 311.321 344.971 312.335 344.683 313.28C337.872 335.912 323.128 371.544 311.247 368.252ZM378.341 293.566C370.31 297.949 316.795 275.391 279.365 258.618C278.738 258.338 278.215 257.877 277.866 257.297C277.516 256.718 277.357 256.047 277.409 255.377C277.461 254.706 277.722 254.067 278.158 253.546C278.593 253.025 279.181 252.646 279.843 252.461C304.18 245.687 332.775 237.943 357.049 229.658C358.003 229.335 359.043 229.353 359.984 229.709C360.925 230.065 361.706 230.737 362.188 231.603C373.729 252.285 389.119 287.693 378.341 293.566ZM371.718 194.419C369.207 203.063 315.041 224.077 276.431 238.066C275.784 238.3 275.08 238.335 274.413 238.167C273.746 237.999 273.148 237.635 272.698 237.124C272.249 236.613 271.972 235.98 271.903 235.31C271.833 234.641 271.975 233.966 272.311 233.377C284.594 211.768 299.228 186.554 310.394 163.935C310.833 163.048 311.58 162.343 312.502 161.945C313.425 161.546 314.462 161.481 315.429 161.76C338.566 168.413 375.081 182.815 371.718 194.419Z"/>`},
	"perch":  {"0 0 24 24", `<path fill-rule="evenodd" d="M4 3h9.9c3.4 0 6.1 2.7 6.1 6.1 0 3.4-2.7 6.1-6.1 6.1h-2.8v5.8H4V3zm5 4v4.2h4.9c1.2 0 2.1-.9 2.1-2.1s-.9-2.1-2.1-2.1H9z"/><path d="M16.2 8.6l5.3 1.2-5.3 1.6z"/>`},
	"pi":     {"0 0 800 800", `<path fill="#F09082" d="M165.29 165.29H517.36V400H400V282.65H165.29Z"/><path fill="#4D9ABF" d="M165.29 282.65H282.65V400H400V517.36H282.65V634.72H165.29Z"/><path fill="#F1BE58" d="M517.36 400H634.72V634.72H517.36Z"/>`},
	// The usage island's providers. OpenCode's square prompt mark, Ollama's
	// llama head and Vercel's triangle come from Simple Icons' 24×24
	// outlines; OpenKodo's mark is its favicon, cream strokes and the orange
	// dot, drawn in its own colours on the island's dark chip.
	"opencode":    {"0 0 24 24", `<path d="M22 24H2V0h20zM17 4.8H7v14.4h10z"/>`},
	"vercel":      {"0 0 24 24", `<path d="m12 1.608 12 20.784H0Z"/>`},
	"deepseek":    {"0 0 64 64", `<path d="M9 33c0-11 9-19 20-19 9 0 15 4 18 10l7-5c2-1 3 1 2 3l-4 6c1 2 1 4 1 6 0 13-10 21-23 21S9 46 9 33z" fill="none" stroke="#4D6BFE" stroke-width="4" stroke-linejoin="round"/><circle cx="25" cy="29" r="3" fill="#4D6BFE"/><path d="M34 44c4-2 7-5 8-9" fill="none" stroke="#4D6BFE" stroke-width="3" stroke-linecap="round"/>`},
	"commandcode": {"0 0 64 64", `<path d="M16 20l12 12-12 12" fill="none" stroke="#F4F1EA" stroke-width="5" stroke-linecap="round" stroke-linejoin="round"/><path d="M34 44h14" fill="none" stroke="#F4F1EA" stroke-width="5" stroke-linecap="round"/>`},
	"openkodo":    {"0 0 64 64", `<path d="M18 16v32M18 33l18-17M18 33l20 15" fill="none" stroke="#F4F1EA" stroke-width="5" stroke-linecap="round" stroke-linejoin="round"/><circle cx="47" cy="17" r="5" fill="#FF6A3D"/>`},
	"ollama":      {"0 0 24 24", `<path d="M16.361 10.26a.894.894 0 0 0-.558.47l-.072.148.001.207c0 .193.004.217.059.353.076.193.152.312.291.448.24.238.51.3.872.205a.86.86 0 0 0 .517-.436.752.752 0 0 0 .08-.498c-.064-.453-.33-.782-.724-.897a1.06 1.06 0 0 0-.466 0zm-9.203.005c-.305.096-.533.32-.65.639a1.187 1.187 0 0 0-.06.52c.057.309.31.59.598.667.362.095.632.033.872-.205.14-.136.215-.255.291-.448.055-.136.059-.16.059-.353l.001-.207-.072-.148a.894.894 0 0 0-.565-.472 1.02 1.02 0 0 0-.474.007Zm4.184 2c-.131.071-.223.25-.195.383.031.143.157.288.353.407.105.063.112.072.117.136.004.038-.01.146-.029.243-.02.094-.036.194-.036.222.002.074.07.195.143.253.064.052.076.054.255.059.164.005.198.001.264-.03.169-.082.212-.234.15-.525-.052-.243-.042-.28.087-.355.137-.08.281-.219.324-.314a.365.365 0 0 0-.175-.48.394.394 0 0 0-.181-.033c-.126 0-.207.03-.355.124l-.085.053-.053-.032c-.219-.13-.259-.145-.391-.143a.396.396 0 0 0-.193.032zm.39-2.195c-.373.036-.475.05-.654.086-.291.06-.68.195-.951.328-.94.46-1.589 1.226-1.787 2.114-.04.176-.045.234-.045.53 0 .294.005.357.043.524.264 1.16 1.332 2.017 2.714 2.173.3.033 1.596.033 1.896 0 1.11-.125 2.064-.727 2.493-1.571.114-.226.169-.372.22-.602.039-.167.044-.23.044-.523 0-.297-.005-.355-.045-.531-.288-1.29-1.539-2.304-3.072-2.497a6.873 6.873 0 0 0-.855-.031zm.645.937a3.283 3.283 0 0 1 1.44.514c.223.148.537.458.671.662.166.251.26.508.303.82.02.143.01.251-.043.482-.08.345-.332.705-.672.957a3.115 3.115 0 0 1-.689.348c-.382.122-.632.144-1.525.138-.582-.006-.686-.01-.853-.042-.57-.107-1.022-.334-1.35-.68-.264-.28-.385-.535-.45-.946-.03-.192.025-.509.137-.776.136-.326.488-.73.836-.963.403-.269.934-.46 1.422-.512.187-.02.586-.02.773-.002zm-5.503-11a1.653 1.653 0 0 0-.683.298C5.617.74 5.173 1.666 4.985 2.819c-.07.436-.119 1.04-.119 1.503 0 .544.064 1.24.155 1.721.02.107.031.202.023.208a8.12 8.12 0 0 1-.187.152 5.324 5.324 0 0 0-.949 1.02 5.49 5.49 0 0 0-.94 2.339 6.625 6.625 0 0 0-.023 1.357c.091.78.325 1.438.727 2.04l.13.195-.037.064c-.269.452-.498 1.105-.605 1.732-.084.496-.095.629-.095 1.294 0 .67.009.803.088 1.266.095.555.288 1.143.503 1.534.071.128.243.393.264.407.007.003-.014.067-.046.141a7.405 7.405 0 0 0-.548 1.873c-.062.417-.071.552-.071.991 0 .56.031.832.148 1.279L3.42 24h1.478l-.05-.091c-.297-.552-.325-1.575-.068-2.597.117-.472.25-.819.498-1.296l.148-.29v-.177c0-.165-.003-.184-.057-.293a.915.915 0 0 0-.194-.25 1.74 1.74 0 0 1-.385-.543c-.424-.92-.506-2.286-.208-3.451.124-.486.329-.918.544-1.154a.787.787 0 0 0 .223-.531c0-.195-.07-.355-.224-.522a3.136 3.136 0 0 1-.817-1.729c-.14-.96.114-2.005.69-2.834.563-.814 1.353-1.336 2.237-1.475.199-.033.57-.028.776.01.226.04.367.028.512-.041.179-.085.268-.19.374-.431.093-.215.165-.333.36-.576.234-.29.46-.489.822-.729.413-.27.884-.467 1.352-.561.17-.035.25-.04.569-.04.319 0 .398.005.569.04a4.07 4.07 0 0 1 1.914.997c.117.109.398.457.488.602.034.057.095.177.132.267.105.241.195.346.374.43.14.068.286.082.503.045.343-.058.607-.053.943.016 1.144.23 2.14 1.173 2.581 2.437.385 1.108.276 2.267-.296 3.153-.097.15-.193.27-.333.419-.301.322-.301.722-.001 1.053.493.539.801 1.866.708 3.036-.062.772-.26 1.463-.533 1.854a2.096 2.096 0 0 1-.224.258.916.916 0 0 0-.194.25c-.054.109-.057.128-.057.293v.178l.148.29c.248.476.38.823.498 1.295.253 1.008.231 2.01-.059 2.581a.845.845 0 0 0-.044.098c0 .006.329.009.732.009h.73l.02-.074.036-.134c.019-.076.057-.3.088-.516.029-.217.029-1.016 0-1.258-.11-.875-.295-1.57-.597-2.226-.032-.074-.053-.138-.046-.141.008-.005.057-.074.108-.152.376-.569.607-1.284.724-2.228.031-.26.031-1.378 0-1.628-.083-.645-.182-1.082-.348-1.525a6.083 6.083 0 0 0-.329-.7l-.038-.064.131-.194c.402-.604.636-1.262.727-2.04a6.625 6.625 0 0 0-.024-1.358 5.512 5.512 0 0 0-.939-2.339 5.325 5.325 0 0 0-.95-1.02 8.097 8.097 0 0 1-.186-.152.692.692 0 0 1 .023-.208c.208-1.087.201-2.443-.017-3.503-.19-.924-.535-1.658-.98-2.082-.354-.338-.716-.482-1.15-.455-.996.059-1.8 1.205-2.116 3.01a6.805 6.805 0 0 0-.097.726c0 .036-.007.066-.015.066a.96.96 0 0 1-.149-.078A4.857 4.857 0 0 0 12 3.03c-.832 0-1.687.243-2.456.698a.958.958 0 0 1-.148.078c-.008 0-.015-.03-.015-.066a6.71 6.71 0 0 0-.097-.725C8.997 1.392 8.337.319 7.46.048a2.096 2.096 0 0 0-.585-.041Zm.293 1.402c.248.197.523.759.682 1.388.03.113.06.244.069.292.007.047.026.152.041.233.067.365.098.76.102 1.24l.002.475-.12.175-.118.178h-.278c-.324 0-.646.041-.954.124l-.238.06c-.033.007-.038-.003-.057-.144a8.438 8.438 0 0 1 .016-2.323c.124-.788.413-1.501.696-1.711.067-.05.079-.049.157.013zm9.825-.012c.17.126.358.46.498.888.28.854.36 2.028.212 3.145-.019.14-.024.151-.057.144l-.238-.06a3.693 3.693 0 0 0-.954-.124h-.278l-.119-.178-.119-.175.002-.474c.004-.669.066-1.19.214-1.772.157-.623.434-1.185.68-1.382.078-.062.09-.063.159-.012z"/>`},
	"amp":         {"0 0 1024 1024", `<rect width="1024" height="1024" rx="180" fill="#152A20"/><path transform="translate(113 302.27) scale(2.8362989324)" fill="#DFDFC1" d="M236.014 20C260.431 20.0001 280.602 37.4115 280.603 64.7432C280.602 93.5337 260.065 114.166 233.52 114.166C224.158 114.166 215.639 112.422 208.63 108.49C202.886 105.27 198.203 100.605 194.919 94.3379L188.115 141.822L187.946 143.016H174.214L174.448 141.423L191.772 22.4941H205.372L203.937 31.3369C212.143 23.8608 223.2 20.0002 236.014 20ZM47.082 20.1543C56.4435 20.1543 65.0012 21.8991 72.0488 25.8486C77.8222 29.0831 82.5323 33.7713 85.8271 40.085L88.1201 23.6924L88.2861 22.4932H101.863L89.1611 110.633L88.9873 111.826H75.4092L76.7227 102.855C68.5854 110.456 57.3981 114.323 44.5889 114.323C20.1709 114.323 0.000167223 96.9087 0 69.5771C0.000149745 40.7854 20.54 20.1549 47.082 20.1543ZM116.234 110.636L116.061 111.827H102.485L115.351 23.6855L115.521 22.4941H129.083L116.234 110.636ZM140.673 110.636L140.499 111.827H126.924L139.789 23.6855L139.96 22.4941H153.521L140.673 110.636ZM177.958 22.4941L165.108 110.636L164.935 111.827H151.36L164.225 23.6855L164.396 22.4941H177.958ZM48.4854 31.9844C27.8638 31.985 14.0133 48.3799 14.0127 68.9521C14.0127 77.7907 16.8094 86.1771 22.3145 92.334C27.7973 98.4657 36.0631 102.493 47.2402 102.493C67.8534 102.493 81.7122 85.9487 81.7129 65.3682C81.7129 55.4076 78.2493 47.0792 72.4131 41.2441C66.5794 35.4088 58.2871 31.9844 48.4854 31.9844ZM233.362 31.8291C212.749 31.8297 198.89 48.3716 198.89 68.9521C198.89 78.9123 202.356 87.2403 208.189 93.0742C214.023 98.9107 222.315 102.336 232.116 102.336C252.738 102.335 266.589 85.9407 266.59 65.3682C266.59 56.5296 263.795 48.1424 258.29 41.9863C252.807 35.8551 244.542 31.8291 233.362 31.8291Z"/>`},
}

// logoSource draws a brand mark as a filled path. Unlike iconSource it has
// no stroke, so the logo's own shape carries the weight.
func logoSource(name, color string) ui.ImageSource {
	key := "logo:" + name + "|" + color
	if v, ok := iconCache.Load(key); ok {
		return v.(ui.ImageSource)
	}
	mark, ok := logoMarks[name]
	if !ok {
		return nil
	}
	svg := fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="%s" fill="%s">%s</svg>`,
		mark.viewBox, color, mark.body,
	)
	src, err := ui.DecodeImage([]byte(svg))
	if err != nil {
		return nil
	}
	iconCache.Store(key, src)
	return src
}

// claudeBrand is the coral of Claude's mark; it reads on both themes, so it
// does not follow the text colour the way a monochrome logo does.
const claudeBrand = "#d97757"

// perchBrand is the green of Perch's own mark.
const perchBrand = "#3f7a5a"

// agentLogoSource picks an agent's mark and its colour, fitted to the box it
// is drawn in. Vendors pad their marks by different amounts in their own
// viewBoxes, so the mark is centred on its ink and scaled to one target: a
// full-bleed square and a thin glyph then read as the same size in a row.
func agentLogoSource(kind agentKind, tk tokens) ui.ImageSource {
	if kind == agentSweet {
		// Sweet's mark is its Prism Swirl Lollipop app icon, which carries
		// its own obsidian tile and rainbow rim; keep it in full colour.
		if v, ok := iconCache.Load("brand:sweet"); ok {
			return v.(ui.ImageSource)
		}
		raw, err := iconFiles.ReadFile("icons/sweet.png")
		if err != nil {
			return nil
		}
		src, err := ui.DecodeImage(raw)
		if err != nil {
			return nil
		}
		iconCache.Store("brand:sweet", src)
		return src
	}
	color := colorHex(tk.Foreground)
	switch kind {
	case agentClaude:
		color = claudeBrand
	case agentPerch:
		color = perchBrand
	}
	return fittedLogoSource(kind, color)
}

// fittedLogoSource is logoSource with fitLogoMark's ink fitting applied. It is
// cached under its own key so the plain logoSource stays as it was for the
// provider chips, which carry their own sizes.
func fittedLogoSource(kind agentKind, color string) ui.ImageSource {
	key := "fitted-logo:" + string(kind) + "|" + color
	if v, ok := iconCache.Load(key); ok {
		return v.(ui.ImageSource)
	}
	mark, ok := logoMarks[string(kind)]
	if !ok {
		return nil
	}
	svg := fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="%s" fill="%s">%s</svg>`,
		mark.viewBox, color, fittedLogoMark(kind, mark, 0.92),
	)
	src, err := ui.DecodeImage([]byte(svg))
	if err != nil {
		return nil
	}
	iconCache.Store(key, src)
	return src
}

// menuIconCache keeps the menu's images, which mygo makes once and shares
// across the menus that show them: an agent's mark, and the terminal glyph.
var menuIconCache sync.Map // "agent:claude", "terminal" -> *mygo.MenuIcon

// agentMenuIcon is the mark a new-session menu item shows for an agent. The
// vendors' marks keep their own colours; a monochrome mark is a template, so
// it follows the menu's text colour in a light or dark menu.
func agentMenuIcon(kind agentKind) *mygo.MenuIcon {
	key := "agent:" + string(kind)
	if v, ok := menuIconCache.Load(key); ok {
		return v.(*mygo.MenuIcon)
	}
	if kind == agentSweet {
		raw, err := iconFiles.ReadFile("icons/sweet.png")
		if err != nil {
			return nil
		}
		icon, err := mygo.NewMenuIcon(raw, false)
		if err != nil {
			return nil
		}
		menuIconCache.Store(key, icon)
		return icon
	}
	mark, ok := logoMarks[string(kind)]
	if !ok {
		return nil
	}
	color, template := "#000000", true
	switch kind {
	case agentClaude:
		color, template = claudeBrand, false
	case agentPerch:
		color, template = perchBrand, false
	case agentOmp, agentPi, agentAmp:
		// Their marks carry their own colours and fills.
		template = false
	}
	svg := ui.MustParseSVG([]byte(fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="%s" fill="%s">%s</svg>`,
		mark.viewBox, color, fitLogoMark(kind, mark),
	)))
	icon, err := mygo.NewMenuIconSVG(svg, template)
	if err != nil {
		return nil
	}
	menuIconCache.Store(key, icon)
	return icon
}

// fitLogoMark centres a logo's ink and scales it to the same target size in
// every menu item. Vendors pad their marks by different amounts in their own
// viewBoxes, so a full-bleed app icon and a thin glyph would otherwise read
// as different sizes beside one another.
func fitLogoMark(kind agentKind, mark logoMark) string {
	return fittedLogoMark(kind, mark, 14.0/16.0) // of the menu icon's box
}

// fittedLogoMark centres a logo's ink and scales it so its longest side fills
// target of the box. The menu asks for 14/16 of its box; a sidebar row's mark
// is small enough that a mark padded like Droid's would otherwise read one
// size smaller than the glyph beside it.
func fittedLogoMark(kind agentKind, mark logoMark, target float64) string {
	const pixels = 64
	vw, vh := logoViewBox(mark.viewBox)
	base := ui.MustParseSVG([]byte(fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="%s" fill="#000000">%s</svg>`,
		mark.viewBox, mark.body,
	)))
	img := base.Image(pixels, pixels, color.Black)
	minX, minY, maxX, maxY := pixels, pixels, -1, -1
	for y := 0; y < pixels; y++ {
		for x := 0; x < pixels; x++ {
			_, _, _, a := img.At(x, y).RGBA()
			if a < 0x1000 {
				continue
			}
			if x < minX {
				minX = x
			}
			if y < minY {
				minY = y
			}
			if x > maxX {
				maxX = x
			}
			if y > maxY {
				maxY = y
			}
		}
	}
	if maxX < minX || maxY < minY {
		return mark.body
	}
	inkW := float64(maxX-minX+1) / pixels * vw
	inkH := float64(maxY-minY+1) / pixels * vh
	longest := inkW
	if inkH > longest {
		longest = inkH
	}
	shortest := vw
	if vh < shortest {
		shortest = vh
	}
	if longest <= 0 || shortest <= 0 {
		return mark.body
	}
	scale := target * shortest / longest * menuLogoScale(kind)
	cx := (float64(minX+maxX) + 1) / 2 / pixels * vw
	cy := (float64(minY+maxY) + 1) / 2 / pixels * vh
	return fmt.Sprintf(`<g transform="translate(%g %g) scale(%g) translate(%g %g)">%s</g>`,
		vw/2, vh/2, scale, -cx, -cy, mark.body)
}

// menuLogoScale nudges the marks whose shape carries less ink than the full
// squares beside them, so their optical size matches at menu size.
func menuLogoScale(kind agentKind) float64 {
	switch kind {
	case agentOmp:
		return 1.05
	case agentDevin, agentGrok:
		return 1.12
	case agentDroid:
		return 0.96
	case agentPi:
		return 1.03
	}
	return 1
}

// logoViewBox reads the width and height of a logo's viewBox; every mark in
// logoMarks is square, but a malformed one falls back to 24.
func logoViewBox(viewBox string) (float64, float64) {
	var x, y, w, h float64
	if _, err := fmt.Sscanf(viewBox, "%g %g %g %g", &x, &y, &w, &h); err != nil || w <= 0 || h <= 0 {
		return 24, 24
	}
	return w, h
}

// terminalMenuIcon is the terminal glyph beside the menu's default item,
// drawn as a template so it takes the menu's own text colour.
func terminalMenuIcon() *mygo.MenuIcon {
	if v, ok := menuIconCache.Load("terminal"); ok {
		return v.(*mygo.MenuIcon)
	}
	raw, err := iconFiles.ReadFile("icons/terminal.png")
	if err != nil {
		return nil
	}
	icon, err := mygo.NewMenuIcon(raw, true)
	if err != nil {
		return nil
	}
	menuIconCache.Store("terminal", icon)
	return icon
}

var iconCache sync.Map // "name|color" -> ui.ImageSource

func iconSource(name, tint string) ui.ImageSource {
	key := name + "|" + tint
	if v, ok := iconCache.Load(key); ok {
		return v.(ui.ImageSource)
	}
	raw, err := iconFiles.ReadFile("icons/" + name + ".png")
	if err != nil {
		return nil
	}
	mask, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	r, g, b := hexColor(tint)
	bounds := mask.Bounds()
	tinted := image.NewNRGBA(bounds)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			_, _, _, a := mask.At(x, y).RGBA()
			if a == 0 {
				continue
			}
			tinted.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: uint8(a >> 8)})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, tinted); err != nil {
		return nil
	}
	src, err := ui.DecodeImage(buf.Bytes())
	if err != nil {
		return nil
	}
	iconCache.Store(key, src)
	return src
}

// hexColor parses the "#rrggbb" colour iconSource is given.
func hexColor(s string) (r, g, b uint8) {
	if len(s) != 7 || s[0] != '#' {
		return 0, 0, 0
	}
	v, err := strconv.ParseUint(s[1:], 16, 32)
	if err != nil {
		return 0, 0, 0
	}
	return uint8(v >> 16), uint8(v >> 8), uint8(v)
}

func colorHex(c ui.Color) string {
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

// sidebarMaterial mirrors the user's choice to draw the sidebar in the
// system's material. It starts off: the sidebar then takes the canvas's
// colour, so one surface wraps the panes. loadSettings and the switch in
// Settings keep it current.
var sidebarMaterial bool

// liquid reports whether the window leaves the sidebar's surface bare for the
// system's material: the setting and a window the system gives a material to.
// Off, the sidebar and the canvas paint the theme's own colours.
func liquid(c *ui.Context) bool { return sidebarMaterial && c.Vibrancy() }

// controlWash paints el with the theme's own ink: a hovered button, the
// search field or the selected row reads as the theme's wash on the sidebar's
// material. It is not a second glass view: a tinted glass there samples the
// already-frozen window and its regular style lightens whatever it sits on,
// so in light mode the wash vanishes into the material and in dark mode it
// lifts into a flat, desaturated grey. wash is how much ink: a hover is
// 0.045, a selection 0.09. Where the sidebar is painted, fallback fills it as
// before.
func controlWash(c *ui.Context, el ui.Element, tk tokens, wash float32, fallback ui.Color) ui.Element {
	if !liquid(c) {
		return el.Background(fallback)
	}
	return el.Background(tk.Foreground.Alpha(wash))
}

// pressScale is how far a control shrinks while the pointer holds it down:
// enough to feel the press, not enough to read as a bounce. The same value
// the button in a dialog takes, so the whole app answers a press alike.
const pressScale float32 = 0.97

// pressFeedback makes a control answer the press that is holding it down.
// A hover says the pointer found the control; a press says the click landed,
// and without it a button that acts on release reads as though nothing
// happened between the press and the result. The scale is a drawn transform,
// so the row it sits in keeps its size and its neighbours do not move.
func pressFeedback(el ui.Element) ui.Element {
	if !el.Pressed() {
		return el
	}
	return el.Scale(pressScale, pressScale)
}

// hoverWash is what a control takes under the pointer. On the glass chrome it
// is the system's own material, as a notification banner is: it frosts what
// is behind it and lights its own rim, instead of being a flat wash of ink
// that reads as a grey block laid on the surface. The material cannot be
// animated the way a colour can, so it is always there and its opacity is
// what eases: at rest it is fully transparent, and the pointer brings it in.
//
// With the glass chrome off it is the ink wash the app had before, so the
// switch still turns the whole look over at once.
func hoverWash(c *ui.Context, el ui.Element, tk tokens) ui.Element {
	hovered := el.Hovered()
	if glassChrome() && liquid(c) {
		// The material is only there while the pointer is. A native glass
		// is its own layer under the page, so an element's opacity does not
		// reach it: a material that is always set is always drawn, which is
		// what put a pane of glass behind every button at rest. It arrives
		// and leaves with the pointer instead, and the fade is the colour
		// wash underneath, which the material covers while it shows.
		if hovered {
			return el.Material(noticeGlass(tk))
		}
		return el.Background(ui.Transparent)
	}
	target := ui.Transparent
	if hovered {
		target = hoverInk(c, tk)
	}
	return el.Background(el.AnimateColor("hoverWash", target,
		ui.Animation{Duration: hoverMotion, Ease: ui.EaseOut}))
}

// hoverInk is the colour hoverWash settles on for this surface.
func hoverInk(c *ui.Context, tk tokens) ui.Color {
	if !glassChrome() {
		// The old flat hover: a quiet step of the control surface, not the
		// ink wash the glass chrome uses.
		return tk.Active
	}
	if !liquid(c) {
		return tk.Foreground.Alpha(0.05)
	}
	return tk.Foreground.Alpha(0.08)
}

// iconButton is a 26pt hit area with an SF Symbol and a quiet hover state,
// in place of mygo's default button chrome. A hint, when given, is the
// tooltip the pointer shows over it.
func iconButton(c *ui.Context, tk tokens, name string, action func(), hint ...string) {
	iconButtonSized(c, tk, name, iconSize, 17, iconOnMaterial, action, hint...)
}

// iconGlass is what a button's hover sits on.
type iconGlass uint8

const (
	// iconOnMaterial is the window's material, as a sidebar's.
	iconOnMaterial iconGlass = iota
	// iconOnCard is a pane card's own surface.
	iconOnCard
	// iconInFrame is a surface the frame paints, as the drawer's.
	iconInFrame
)

// iconButtonOnCard is iconButton over a pane card.
func iconButtonOnCard(c *ui.Context, tk tokens, name string, action func(), hint ...string) {
	iconButtonSized(c, tk, name, iconSize, 17, iconOnCard, action, hint...)
}

// iconButtonInFrame is iconButton over a surface the frame paints, as the
// drawer's.
func iconButtonInFrame(c *ui.Context, tk tokens, name string, action func(), hint ...string) {
	iconButtonSized(c, tk, name, iconSize, 17, iconInFrame, action, hint...)
}

// iconButtonSmall is the list-row size: it sits quieter beside 12pt text.
// A hint, when given, is the tooltip the pointer shows over it.
func iconButtonSmall(c *ui.Context, tk tokens, name string, action func(), hint ...string) {
	iconButtonSized(c, tk, name, iconSmallSize, 15, iconOnMaterial, action, hint...)
}

// iconMenuButton is iconButton that opens a menu. The menu is built when it
// opens, so the host list is read fresh instead of at startup. A hint, when
// given, is the tooltip the pointer shows over it.
func iconMenuButton(c *ui.Context, tk tokens, name string, build func(m *ui.Menu), hint ...string) ui.Element {
	return iconMenuButtonSized(c, tk, name, iconSize, 17, build, hint...)
}

// iconMenuButtonSmall is iconMenuButton at the list-row size, beside 12pt
// text: the menu opens from the glyph itself, as the row has no button chrome
// to show.
func iconMenuButtonSmall(c *ui.Context, tk tokens, name string, build func(m *ui.Menu), hint ...string) ui.Element {
	return iconMenuButtonSized(c, tk, name, iconSmallSize, 15, build, hint...)
}

func iconMenuButtonSized(c *ui.Context, tk tokens, name string, size, glyph float32, build func(m *ui.Menu), hint ...string) ui.Element {
	el := ui.Row(c).Width(size).Height(size).Radius(chromeRadius).
		Center().Cursor(ui.CursorPointer)
	el = hoverWash(c, el, tk)
	el = pressFeedback(el)
	if len(hint) > 0 && hint[0] != "" {
		// The glyph is the button's only content, so the hint is also the
		// name assistive technology reads for it.
		el = el.Tooltip(hint[0]).Label(hint[0])
	}
	el.Menu(build).Children(func() {
		if src := iconSource(name, colorHex(tk.MutedForeground)); src != nil {
			// The glyph sits inside the button: the press has to reach the
			// button so its menu opens.
			ui.Image(c, src).Width(glyph).Height(glyph).IgnoreInput(true)
		}
	})
	return el
}

func iconButtonSized(c *ui.Context, tk tokens, name string, size, glyph float32, place iconGlass, action func(), hint ...string) ui.Element {
	el := ui.Row(c).Width(size).Height(size).Radius(chromeRadius).
		Center().Cursor(ui.CursorPointer)
	if place != iconOnMaterial {
		// The hairline the hover adds is reserved while it is away, so the
		// glyph does not move as the pointer comes and goes.
		el = el.Border(1, ui.Transparent)
	}
	// Every surface takes the same wash: a card, the drawer's frame and the
	// window's material differ in what shows through, not in how a control
	// answers the pointer. It eases in and out, so the glyph does not flash.
	el = hoverWash(c, el, tk)
	el = pressFeedback(el)
	// A button, not just a picture: it takes the keyboard focus, Enter and
	// Space press it, and assistive technology reads the hint as its name.
	el = el.OnClick(action).Focusable().Role(ui.RoleButton)
	if len(hint) > 0 && hint[0] != "" {
		el = el.Tooltip(hint[0]).Label(hint[0])
	}
	el.Children(func() {
		if src := iconSource(name, colorHex(tk.MutedForeground)); src != nil {
			// The image is its own hit target: a click on it does not
			// reach the row behind it.
			ui.Image(c, src).Width(glyph).Height(glyph).OnClick(action)
		}
	})
	return el
}
